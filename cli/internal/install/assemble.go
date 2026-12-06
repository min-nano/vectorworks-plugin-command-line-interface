package install

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/edition"
	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/registry"
)

// RecordFile はインストールの記録（docs/registry.md「インストールの記録」。2025 は
// vw2025-install.json）。
const RecordFile = edition.Command + "-install.json"

// recordVersion は読み取りと書き込みの対象とする record_version。
const recordVersion = 1

// Record はインストールの記録。プラグインのフォルダの中にのみ配置し、フォルダと共に差し替える。
type Record struct {
	RecordVersion int            `json:"record_version"`
	Name          string         `json:"name"`
	Registry      string         `json:"registry"`
	Tag           string         `json:"tag"`
	Target        string         `json:"target"`
	Module        string         `json:"module"`
	Hooks         registry.Hooks `json:"hooks"`
	// インストールした版の install のフックがまだ通過していない。構築する際に書き込み、
	// フックが通過したら除去する（フックが失敗して新しい版を残置した場合も、フックの途中で停止した
	// 場合も残る）。前のタグ（previousTag）はこれで決定する（<Work>/old/<name>/ の残存の状態から
	// 推測しない）。
	HookPending bool `json:"hook_pending,omitempty"`
	// 動作中に差し替えられる部分（マニフェストの live を複製する。宣言していなければ nil）。動作中の
	// 差し替えの後は、paths を新しい版の順とする（次の差し替えで外す順の元になる）。
	Live *registry.Live `json:"live,omitempty"`
	// 動作中の差し替えの途中（差し替えるタグ）。パスの名前を変更する前に書き込み、完了したら除去する。
	// これがある間は、同じタグでもインストールを完了していないものとして扱う。
	LivePending string `json:"live_pending,omitempty"`
}

// trimBOM は先頭の UTF-8 の BOM を除去する（記録とフックの出力で許容する。同一の規則を 1 か所に
// 配置する）。
func trimBOM(data []byte) []byte {
	return bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
}

// writeRecord は記録を dir に書き込む（dir は構築の場所であるため、一時ファイルも dir に書き込む）。
func writeRecord(dir string, record *Record) error {
	// 文字列・文字列の配列・真偽値のみの構造体であるため、失敗しない。
	data, _ := json.MarshalIndent(record, "", "\t")
	return replaceFile(filepath.Join(dir, RecordFile), dir, append(data, '\n'))
}

// clearHookPending は、<Plug-Ins>/<name>/ の記録から hook_pending を除去する（無ければ何もしない）。
// 一時ファイルは <Plug-Ins>/<name>/ ではなく <Work>/staging/<name>/ に書き込む。失敗した場合に
// 削除するものと、書き込みの途中で停止した場合（電源断）の残存物が、いずれも install の削除して
// よいもの（構築の場所。CLAUDE.md の遵守事項 9）に収まり、プラグインのフォルダに残らないように。
// 名前の変更で置換できるのは、<Plug-Ins> と <Work> が同一のボリュームにある前提による（遵守事項 3）。
// 構築の場所は、差し替えの後は存在せず（<Plug-Ins>/<name>/ へ移動した）、同じタグでフックのみを実行した
// 場合は前の回の残りがありうる。前の回の残りの削除を試みてから作成し、置換の後で、この関数が作成した
// 構築の場所と zip（もう不要）を削除する（削除できなくても、finishInstall の後処理と次の回が削除する。
// この後の settleOld の discard も、構築の場所を削除してから使用する）。
func clearHookPending(p places) error {
	return editRecord(p.dest, func(fields map[string]json.RawMessage) bool {
		if _, ok := fields["hook_pending"]; !ok {
			return false
		}
		delete(fields, "hook_pending")
		return true
	}, func(path string, data []byte) error {
		// 前の回の残りがあれば先に削除を試みる（構築の場所にファイルが残っていると作成できない。discard の残した
		// 前の版は、removeStaging が移動を Sync してから削除する）。削除できなくても（ウイルス対策が開いている
		// など）、残りが無関係のファイルを含むフォルダであれば、一時ファイルはその中に書き込める（名前は回ごとに
		// 異なる）ため、ここでは失敗としない（失敗とすると、残りを削除できるまで、フックの成功を記録できない）。
		_ = removeStaging(p)
		if err := mkdirAllSynced(p.stageDir, 0o700); err != nil {
			return err
		}
		err := replaceFile(path, p.stageDir, data)
		// この関数が作成した構築の場所を削除する（前の回の残りを削除できなかった場合は、それも削除を試みる。
		// removeStaging の Sync の順序を保つため、removeAll を直接使用しない）。
		_ = removeStaging(p)
		return err
	})
}

// editRecord は dest の記録の項目を edit で書き換え、write で置換する（edit が偽を返せば書き込まない）。
// 読み取った JSON の項目をそのまま書き戻し、この CLI の知らない項目（新しい CLI が
// 書き込んだもの）も欠落させない。write は一時ファイルの場所を決める（clearHookPending は構築の場所を作成して
// 削除し、install --live は新しい版を置いている構築の場所をそのまま使用する）。
func editRecord(dest string, edit func(fields map[string]json.RawMessage) bool, write func(path string, data []byte) error) error {
	path := filepath.Join(dest, RecordFile)
	// フックが記録を削除した・破損させた場合も、読み取れないという 1 つの誤りとする
	// （通知するのみであり、インストールしたことは変わらない）。
	var fields map[string]json.RawMessage
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(trimBOM(data), &fields)
	}
	if err == nil && fields == nil {
		err = errors.New("not a record: null")
	}
	if err != nil {
		return err
	}
	if !edit(fields) {
		return nil
	}
	// 読み取れた JSON の値と、Marshal できる値のみであるため、失敗しない。
	out, _ := json.MarshalIndent(fields, "", "\t")
	return write(path, append(out, '\n'))
}

// rawJSON は v を JSON の値にする（editRecord に渡す値。文字列と registry.Live のみであり、失敗しない）。
func rawJSON(v any) json.RawMessage {
	data, _ := json.Marshal(v)
	return data
}

// replaceFile は path を data で置換する。tempDir に書き込んで Sync してから名前の変更で置換し、
// 書き込みの途中で停止しても（電源が落ちた）空や半分の記録を残置しない（読み取れない記録では
// install も uninstall も通過しなくなる。durable.go）。tempDir は path と同一のボリュームにある
// ディレクトリ（path の隣か構築の場所）。
func replaceFile(path, tempDir string, data []byte) error {
	// 一時ファイルの名前は回ごとに異なる名前とする（以前から存在するファイルを上書きしたり、
	// 失敗した場合に削除したりしない）。
	temp := filepath.Join(tempDir, filepath.Base(path)+".new-"+stamp())
	err := writeFile(temp, data, 0o644)
	if err == nil {
		err = rename(temp, path)
	}
	// 書き込めなかった・置換できなかった一時ファイル（この回に書き込んだもの）は残置しない。
	if err != nil {
		_ = removeFile(temp)
		return err
	}
	// 置換したことも残す（親のディレクトリを Sync しなければ、電源断の後に前の記録へ戻りうる）。失敗しても置換は
	// 完了しており、前の記録へ戻っても読み取れるため、誤りは無視する。
	_ = syncDir(filepath.Dir(path))
	return nil
}

// readRecord はフォルダの記録を読み取る。無ければ os.ErrNotExist を包んだ誤り。
// 知らない項目は無視し、知らない版・欠落した項目・正しくないフックは読み取れないものとする。
func readRecord(dir string) (*Record, error) {
	data, err := os.ReadFile(filepath.Join(dir, RecordFile))
	if err != nil {
		return nil, err
	}
	// 先頭の BOM は許容する（利用者が BOM を書き込むエディタで保存した記録も読み取る。
	// フックの出力と同様）。
	data = trimBOM(data)
	var raw struct {
		RecordVersion *int `json:"record_version"`
		Record
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("not a record: %v", err)
	}
	switch {
	case raw.RecordVersion == nil:
		return nil, errors.New("record_version is missing")
	case *raw.RecordVersion != recordVersion:
		return nil, fmt.Errorf("unknown record_version %d (this "+edition.Command+" reads %d)", *raw.RecordVersion, recordVersion)
	case raw.Name == "" || raw.Registry == "" || raw.Target == "" || raw.Module == "":
		return nil, errors.New("the record lacks name, registry, target or module")
	case !registry.ValidTag(raw.Tag):
		// タグは初回スクリプトの URL と、利用者に示すコマンドに含まれる。
		return nil, fmt.Errorf("the record has an invalid tag %q", raw.Tag)
	}
	if err := raw.Hooks.Check(); err != nil {
		return nil, err
	}
	if raw.Live != nil {
		if err := raw.Live.CheckWith(raw.Hooks); err != nil {
			return nil, err
		}
	}
	if raw.LivePending != "" && !registry.ValidTag(raw.LivePending) {
		return nil, fmt.Errorf("the record has an invalid live_pending %q", raw.LivePending)
	}
	record := raw.Record
	record.RecordVersion = *raw.RecordVersion
	return &record, nil
}

// moduleExists は、記録の module がフォルダの直下に実在するか（uninstall の安全弁）。
func (r *Record) moduleExists(dir string) bool {
	// フォルダの直下の 1 つの名前のみ。. と記録そのものは、常に存在するため制約にならない
	// （遵守事項 9）。
	if r.Module != filepath.Base(r.Module) || !filepath.IsLocal(r.Module) || r.Module == "." || r.Module == RecordFile {
		return false
	}
	return exists(filepath.Join(dir, r.Module))
}

// checkedRecord は dir の記録を読み取り（読み取れなければ nil）、記録の名前が name で、
// 記録の module が実在するかを返す。削除処理の制約（遵守事項 9）の検証は、全ての箇所でこれのみを
// 使用する。
func checkedRecord(dir, name string) (*Record, bool) {
	record, err := readRecord(dir)
	if err != nil {
		return nil, false
	}
	return record, record.Name == name && record.moduleExists(dir)
}

// validRecord は、dir に名前の一致する記録が存在し、記録の module が実在するか。
func validRecord(dir, name string) bool {
	_, ok := checkedRecord(dir, name)
	return ok
}

// assemble は zip を取得して照合し、<Work>/staging/<name>/ に展開して、モジュールとフックを検証し、
// 記録を書き込む。
func (o *Options) assemble(p places, name, source, tag string, asset registry.Asset) (*Record, error) {
	if err := o.download(asset.URL, p.stageZip, asset.SHA256); err != nil {
		return nil, err
	}
	top, err := extract(p.stageZip, p.stageDir)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", asset.URL, err)
	}
	module, err := findModule(p.stageDir, top, o.Target)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", asset.URL, err)
	}
	// フックのスクリプトが存在することと、インタプリタがこの OS で実行できることを、
	// 差し替えの前に確認する（実行できないフックに差し替えた後で気付くと、その間に起動した
	// Vectorworks の下にインストールを完了できない版が残る）。
	for _, hook := range [][]string{asset.Hooks.Install, asset.Hooks.Uninstall} {
		if hook == nil {
			continue
		}
		if _, err := scriptIn(p.stageDir, hook); err != nil {
			return nil, fmt.Errorf("%s: %w", asset.URL, err)
		}
		if registry.ViaInterpreter(hook) {
			if _, err := o.interpreter(hook[0]); err != nil {
				return nil, fmt.Errorf("%s: %w", asset.URL, err)
			}
		}
	}
	if asset.Live != nil {
		if err := checkLive(p.stageDir, module, asset.Live); err != nil {
			return nil, fmt.Errorf("%s: %w", asset.URL, err)
		}
	}
	// フックが通過するまでは hook_pending（差し替えの後フックが失敗して残置した・フックの途中で
	// 停止した版を区別する）。
	record := &Record{
		RecordVersion: recordVersion,
		Name:          name,
		Registry:      source,
		Tag:           tag,
		Target:        o.Target,
		Module:        module,
		Hooks:         asset.Hooks,
		HookPending:   true,
		Live:          asset.Live,
	}
	if err := writeRecord(p.stageDir, record); err != nil {
		return nil, err
	}
	// 置換の前に、展開した項目を残す（最善の努力。電源断の後に、ファイルの欠けた版が <Plug-Ins> に現れにくいように）。
	syncTree(p.stageDir)
	return record, nil
}

// checkLive は、展開した dir で、live.paths の各パスが実在し（ファイルかフォルダ）、モジュールでも
// モジュールの中でも記録でもなく、中にモジュール（*.vwlibrary・*.vlb）を含まないことを検証する。
// モジュールは殻であり、mac ではバンドルの署名が、Windows では読み込み中であることが差し替えを妨げる。
// 中のモジュールは、Vectorworks が起動時にプラグインとして読み込みうる。live を宣言した版は、
// 動作中に差し替えるか否かによらず、これを満たさなければインストールしない。
func checkLive(dir, module string, live *registry.Live) error {
	for _, p := range live.Paths {
		if registry.PathWithin(p, module) || registry.PathWithin(p, RecordFile) {
			return fmt.Errorf("live.paths has %q, which is the module or the record", p)
		}
		root := filepath.Join(dir, filepath.FromSlash(p))
		info, err := os.Lstat(root)
		if err != nil {
			return fmt.Errorf("live.paths has %q, which is not in the zip", p)
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return fmt.Errorf("live.paths has %q, which is neither a file nor a folder", p)
		}
		err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if isModuleName(entry.Name()) {
				return fmt.Errorf("live.paths has %q, which holds a module %s (Vectorworks may load it)", p, entry.Name())
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// isModuleName は、name がモジュールの拡張子（*.vwlibrary・*.vlb）を持つか（いずれの OS のものも）。
func isModuleName(name string) bool {
	ext := filepath.Ext(name)
	return strings.EqualFold(ext, ".vwlibrary") || strings.EqualFold(ext, ".vlb")
}

// extract は zip を dir へ展開する（docs/registry.md「zip の構成」）。展開先の外へ出る項目・
// シンボリックリンク・\ を区切りに使用した項目・展開すると maxExtracted を超える zip・項目が
// maxEntries を超える zip は拒否する。
// 権限（実行ビット）は保持し、ファイルの時刻は展開した時刻のままとする（古い時刻を付けると、
// 差し替えの前に OS の一時フォルダの整理で削除されうるため）。
//
// 直下の項目の名前（モジュールを探索するため）を返す。
func extract(zipPath, dir string) ([]string, error) {
	reader, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, fmt.Errorf("not a zip: %w", err)
	}
	defer reader.Close()
	// 項目の数を、展開する前に確認する。
	if len(reader.File) > maxEntries {
		return nil, fmt.Errorf("the zip has more than %d entries", maxEntries)
	}
	// 展開した大きさの合計を、展開する前に項目の大きさで確認する（archive/zip は、
	// 項目の大きさを超えて読み取らせない）。
	var total uint64
	for _, file := range reader.File {
		if file.UncompressedSize64 > uint64(maxExtracted)-total {
			return nil, fmt.Errorf("the zip expands to more than %d bytes", maxExtracted)
		}
		total += file.UncompressedSize64
	}
	if err := mkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var top []string
	for _, file := range reader.File {
		name, err := extractFile(file, dir)
		if err != nil {
			return nil, err
		}
		if name != "." && !seen[name] {
			seen[name] = true
			top = append(top, name)
		}
	}
	return top, nil
}

// extractFile は項目を 1 つ dir へ展開し、その最上位の名前を返す（findModule が dir の中で
// 使用するため、名前を検証した後の値から生成する）。
func extractFile(file *zip.File, dir string) (string, error) {
	name := strings.TrimSuffix(file.Name, "/")
	if err := registry.CheckInside(name); err != nil {
		return "", fmt.Errorf("the entry %q: %w", file.Name, err)
	}
	// ./ で始まる項目（zip -r x.zip ./ が生成する）も、正規化してから最上位の名前を取得する。
	top, _, _ := strings.Cut(path.Clean(name), "/")
	if err := writeEntry(file, filepath.Join(dir, filepath.FromSlash(name))); err != nil {
		return "", err
	}
	return top, nil
}

// writeEntry は、検証した項目を path に書き込む（フォルダならば作成する）。
func writeEntry(file *zip.File, path string) error {
	mode := file.Mode()
	switch {
	case mode&os.ModeSymlink != 0:
		return fmt.Errorf("the entry %q is a symbolic link", file.Name)
	case mode.IsDir():
		return mkdirAll(path, 0o755)
	case !mode.IsRegular():
		return fmt.Errorf("the entry %q is not a file", file.Name)
	}
	if err := mkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	// 所有者が読み書きできるようにし、他の権限（実行ビット）は zip のまま保持する。
	perm := mode.Perm() | 0o600
	in, err := file.Open()
	if err != nil {
		return err
	}
	defer in.Close()
	// O_EXCL で、同じ名前の項目が 2 つ存在すれば拒否する。
	out, err := openFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return fmt.Errorf("the entry %q: %w", file.Name, err)
	}
	_, err = io.Copy(out, in)
	// 置換で公開する前にデータの書き出しを完了する（durable.go）。
	if err == nil {
		err = ignoreUnsupported(syncEntry(out))
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	return err
}

// モジュールの拡張子（mac は *.vwlibrary のフォルダ、Windows は *.vlb のファイル）。展開した zip の検証
// （findModule）と、インストールされた CLI のフォルダの判定（PluginsDirOf）が使用する。
const (
	macModuleExt     = ".vwlibrary"
	windowsModuleExt = ".vlb"
)

// findModule は、dir に展開した直下の項目の名前 top の内、モジュール（mac は *.vwlibrary の
// フォルダ、Windows は *.vlb のファイル）が丁度 1 つ存在することを確認し、その名前を返す。
// 拡張子のみでなく、フォルダかファイルかも確認する（Vectorworks が読み込めない形の zip を
// インストールしない）。
func findModule(dir string, top []string, target string) (string, error) {
	ext, folder, kind := windowsModuleExt, false, "file"
	if strings.HasPrefix(target, "macos-") {
		ext, folder, kind = macModuleExt, true, "folder"
	}
	var found []string
	for _, name := range top {
		if strings.EqualFold(filepath.Ext(name), ext) {
			found = append(found, name)
		}
	}
	switch len(found) {
	case 0:
		return "", fmt.Errorf("the zip has no *%s at the top", ext)
	case 1:
		// 展開した直後であるため存在する。存在するか否かの確認の失敗も、形の相違と同様に拒否する。
		info, err := os.Lstat(filepath.Join(dir, found[0]))
		if err != nil || info.IsDir() != folder {
			return "", fmt.Errorf("%s at the top of the zip is not a %s (a *%s is a %s)", found[0], kind, ext, kind)
		}
		return found[0], nil
	}
	return "", fmt.Errorf("the zip has %d *%s at the top (%s); it must have exactly one", len(found), ext,
		strings.Join(found, ", "))
}
