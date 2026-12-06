package install

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/edition"
)

// UninstallResult は uninstall の出力。
type UninstallResult struct {
	Outcome string          `json:"outcome"`
	Name    string          `json:"name"`
	Hook    json.RawMessage `json:"hook,omitempty"`
	// 残存した記録のある <Plug-Ins> の直下のフォルダの名前（全ての名前を出力する）
	Remaining []string `json:"remaining"`
	// 削除できなかった退避した CLI
	Left []string `json:"left"`
}

// Uninstall は <name> をアンインストールする
// （docs/plugin/install-and-update.md「アンインストール」）。レジストリは読み取らず、
// 記録のみで決定する。フックより先にフォルダを <Work>/old/<name>/ へ移動し、フックが失敗したら
// 戻す。Vectorworks が動作していれば何もせずに ErrRunning を返す。
func Uninstall(o Options, name string) (*UninstallResult, error) {
	// cmd も同じ CheckName で先に検証するが、名前から削除するパスを構築するため、
	// ここでも検証する（install と同様）。
	if err := CheckName(name); err != nil {
		return nil, err
	}
	p, err := o.places(name)
	if err != nil {
		return nil, err
	}
	// インストールされていなくても作業領域を整理する（removeStaging・finishUninstall）ため、常に検証する。
	// precheck より先に検証するため、作業領域の誤りは vectorworks_running より優先する（precheck はロックを
	// <Work>/old の下でも読み取るため、リンクを経由させない。また、作業領域の誤りは Vectorworks の終了を待機しても
	// 解消しないため、待機する呼び出し元に 6 を返さない）。
	if err := p.plainWork(); err != nil {
		return nil, err
	}
	// install と同じ precheck で、cli の記録を Vectorworks が動作しているかより先に検証する。
	// ErrRunning（何もしていない）を返すのはここのみであり（上の作業領域の検証の後）、後で判明した場合は
	// 何かを変更した後であるため失敗とする。
	if err := precheck(p, name, true); errors.Is(err, ErrRunning) {
		return &UninstallResult{Outcome: outcomeRunning, Name: name, Remaining: []string{}, Left: []string{}}, err
	} else if err != nil {
		return nil, err
	}

	record, resumed, err := o.takeOut(p, name)
	if err != nil {
		return nil, err
	}
	if record == nil {
		// 前の回が削除しきれなかった構築の場所（discard の残存物）・継続先の無い標識・退避した
		// CLI・空の <Work> も、アンインストールした場合と同様に整理する（初回スクリプトの
		// uninstall が、インストールされていなくても何も残置しないように）。
		_ = removeStaging(p)
		return finishUninstall(p, name, outcomeNotInstalled, nil), nil
	}

	hook, err := o.runHook("uninstall", record.Hooks.Uninstall, hookEnv{
		name: name, tag: record.Tag, target: record.Target, pluginDir: p.oldDir, installDir: p.dest,
	})
	if err != nil {
		// 続きから実行された回は戻さない（OS の整理で一部のみ残存したフォルダかもしれない）。
		if resumed {
			return nil, fmt.Errorf("%w; %s is left as it is (run uninstall again, or delete it and %s)", err, p.oldDir, p.marker)
		}
		// 戻す前にロックを確認する（install の undoHook と同様）。フックの間に起動した
		// Vectorworks の下へフォルダを戻さず、標識を残置して、終了してからの uninstall が続きから
		// 実行できるようにする。
		if running(p) {
			return nil, fmt.Errorf("%w; %s, so %s stays in %s: quit Vectorworks, then run uninstall again "+
				"(it goes on from the hook)", err, startedMeanwhile, name, p.oldDir)
		}
		if renameErr := rename(p.oldDir, p.dest); renameErr != nil {
			return nil, fmt.Errorf("%w; %s cannot be put back (%v): move it back to %s by hand", err, p.oldDir, renameErr, p.dest)
		}
		// 戻したことも残す（durable.go）。
		syncMoves(p.plugins, p.old)
		_ = removeFile(p.marker)
		return nil, fmt.Errorf("%w; %s is put back", err, p.dest)
	}
	// フックの間に Vectorworks が起動していれば削除しない（cli は、移動したフォルダのスプールと
	// ロックを、動作している Vectorworks が使用しているかもしれない）。標識を残置するため、
	// 終了してからの uninstall が続きから実行される。フォルダを移動してフックも実行したため、
	// 「何もしなかった」の ErrRunning（終了コード 6）ではなく、失敗とする。
	if running(p) {
		return nil, fmt.Errorf("the uninstall hook ran, but %s, so %s stays in %s: quit Vectorworks, then run "+
			"uninstall again (it goes on from the hook)", startedMeanwhile, name, p.oldDir)
	}
	// 構築の場所へ移動してから削除する（削除が途中で停止しても、記録の削除された半分のフォルダを
	// old に残置しない）。再実行の案内（run uninstall <name> again）は discard の文言にあるため、
	// ここでは追加しない。discard の誤りは %v で包み、cmd の区別（ErrRunning・RunsInsideError・
	// 使用方法の誤り）が discard の中まで参照しないようにする（ErrRunning を返すのは開始時の
	// 確認のみ）。
	if err := o.discard(p, name, uninstallCommand(name)); err != nil {
		return nil, fmt.Errorf("%s is out of the folder of plug-ins, but %s is not deleted yet: %v", name, p.oldDir, err)
	}
	return finishUninstall(p, name, outcomeUninstalled, hook), nil
}

// takeOut は <Plug-Ins>/<name>/ を検証して、標識を書き込んでから <Work>/old/<name>/ へ移動し
// （手順 2・3）、その記録を返す。前の uninstall が移動した後で停止していれば、移動せずに old の
// 記録を返し、2 つ目を真とする（手順 4 から継続する）。いずれも無ければ record は
// nil（インストールされていない）。
func (o *Options) takeOut(p places, name string) (*Record, bool, error) {
	// install と同じ pluginFolder で決定する（リンク・ファイルは拒否し、調査できなければ
	// インストールされていないとはみなさない）。
	found, err := pluginFolder(p.dest)
	if err != nil {
		return nil, false, fmt.Errorf("%w; nothing is removed", err)
	}
	// old も、確認できなければ何も変更せずに失敗とする（存在しないとみなすと、old に残存した唯一の版を見落とす）。
	// 確認するのは、その判定に必要になった時点（found の場合は記録と実行中の CLI の検証の後。その案内を、old を
	// 確認できない誤りで隠さないため）。なお、<Work>/old そのものを参照できない場合は、先に precheck のロックの
	// 調査が失敗する（old/<name>/ のみを確認できない場合に、この順序が意味を持つ）。
	checkOld := func() (bool, error) {
		there, err := present(p.oldDir)
		if err != nil {
			return false, fmt.Errorf("%w; nothing is removed", checkError(p.oldDir, err, uninstallCommand(name)))
		}
		return there, nil
	}
	if found {
		// 安全弁: 記録の名前がフォルダ名と一致し、記録の module が実在する場合のみ進行する。
		record, ok := checkedRecord(p.dest, name)
		if !ok {
			reason := "its record is missing, unreadable or for another name, or its module is missing"
			if record != nil && record.Name == name {
				reason = fmt.Sprintf("its module %s is missing; run install to repair it first", record.Module)
			}
			return nil, false, fmt.Errorf("%s is not a plug-in that "+edition.Command+" installed (%s); nothing is removed", p.dest, reason)
		}
		// 実行している CLI がフォルダの中にあれば（インストールした cli の vw2026 で uninstall
		// cli）、アンインストールしない。アンインストールすると CLI は使用しなくなるため、
		// フォルダの外で動作する CLI（初回スクリプトの一時フォルダのもの）でアンインストールする。
		// Windows で実行中の自身を削除できずに残置することもない。
		if _, _, inside := o.runsFrom(p.dest); inside {
			return nil, false, &RunsInsideError{Dir: p.dest, Tag: record.Tag}
		}
		oldThere, err := checkOld()
		if err != nil {
			return nil, false, err
		}
		if err := mkdirAllSynced(p.old, 0o700); err != nil {
			return nil, false, err
		}
		// uninstall は <Work>/old/<name>/ を削除しない（遵守事項 9）。install のフックが失敗して
		// Vectorworks が起動した場合の前の版などで、通知せずに削除すると戻せなくなるため。
		// 同じタグ・同じレジストリ・同じ <Plug-Ins> の install が、その install を完了して
		// 整理する。
		if oldThere {
			return nil, false, fmt.Errorf("%s is left by an install that stopped or kept the new version; nothing is removed. "+
				"Run install %s@%s again (from the registry %s, into %s) to finish that install (it cleans this up), "+
				"or delete it, then run uninstall again", p.oldDir, name, record.Tag, record.Registry, p.plugins)
		}
		// 標識を書き込んで <Work>/old を Sync してからフォルダを移動する（移動した後で停止しても、次の uninstall が
		// 続きから実行できる。<Work>/old の Sync は最善の努力で、電源断の後に移動したことのみが残りにくいように。
		// durable.go）。
		// 失敗した場合に削除してよいのは、自身が作成した標識のみ（以前の回のものは削除しない。削除処理の制約）。
		// 存在しないと確認できた場合のみ、自身が作成したとみなす（Lstat の他の誤りでは、存在するものとして扱う）。
		_, statErr := os.Lstat(p.marker)
		created := errors.Is(statErr, fs.ErrNotExist)
		// 書き込みか名前の変更に失敗した標識を残さない（次の uninstall が、中断した uninstall と誤認しないように）。
		// 削除できなければ、再実行の案内の前に削除するよう示す（案内と矛盾しないように、続く手順として付記する）。
		leftMarker := func(err error) error {
			if created && removeFile(p.marker) != nil && exists(p.marker) {
				return fmt.Errorf("%w; before that, delete %s (it is left)", err, p.marker)
			}
			return err
		}
		// 誤り（OpenFile・Sync の *fs.PathError）は標識のパスを含むため、パスを重ねない。
		if err := writeFile(p.marker, nil, 0o600); err != nil {
			return nil, false, leftMarker(fmt.Errorf("cannot write the marker (%w); nothing is removed, run %s again",
				err, uninstallCommand(name)))
		}
		syncMoves(p.old)
		if err := rename(p.dest, p.oldDir); err != nil {
			return nil, false, leftMarker(renameError(p.dest, err, uninstallCommand(name)))
		}
		// 移動したことを、フックが外部のもの（PATH など）を変更する前に残す（最善の努力。install の置換の後と同じく、
		// 移動先を先に Sync する）。電源断で移動の前に戻っても、標識が残るため次の uninstall が続きから実行する。
		syncMoves(p.old, p.plugins)
		return record, false, nil
	}
	oldThere, err := checkOld()
	if err != nil {
		return nil, false, err
	}
	if oldThere {
		// 前の uninstall が、フォルダを移動した後で停止した。標識が無ければ、install が差し替えの
		// 途中で停止したのと区別できない（old が唯一の版かもしれない）。
		// 標識も、確認できなければ何も変更せずに失敗とする（存在しないとみなしても進まないが、理由を取り違えない）。
		markerThere, err := present(p.marker)
		if err != nil {
			return nil, false, fmt.Errorf("%w; nothing is removed", checkError(p.marker, err, uninstallCommand(name)))
		}
		record, ok := checkedRecord(p.oldDir, name)
		// 記録を読み取れなければ（権限・ウイルス対策が開いているなど。存在しないことを除く）、記録が誤って
		// いるとは判断せず、何も変更せずに再実行を案内する（下の案内は削除を示すため、正しい記録の版を
		// 手作業で削除させ、uninstall のフックを実行させないことになる）。
		recordPath := filepath.Join(p.oldDir, RecordFile)
		if _, err := os.ReadFile(recordPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, false, fmt.Errorf("%w; nothing is removed", checkError(recordPath, err, uninstallCommand(name)))
		}
		if !ok {
			// 記録が無い・一致しない・module が無いものは、戻しても uninstall の安全弁が拒否するため、
			// 削除することのみを案内する（vw2026 は削除しない。遵守事項 9）。
			return nil, false, fmt.Errorf("%s, and it has no record that "+edition.Command+" installed %s there "+
				"(or its module is missing), so uninstall does not remove it; copy out anything you need from it "+
				"and delete it", leftHalfway(p), name)
		}
		if !markerThere {
			// uninstall は戻すことを案内する（削除のみとする install と異なる）。手作業で削除すると、
			// uninstall のフックが実行されず、フックが外部で変更したもの（cli なら PATH）が残るため。
			// 戻したものが CLI を欠いていても（install の sidestep）、uninstall は記録と module のみを
			// 確認し、フックを実行してから削除する。
			return nil, false, fmt.Errorf("%s; move it back to %s, then run %s again (it runs the uninstall "+
				"hook and removes it)", leftHalfway(p), p.dest, uninstallCommand(name))
		}
		return record, true, nil
	}
	return nil, false, nil
}

// finishUninstall は、アンインストールを完了した場合（uninstalled）とインストールされていなかった
// 場合（not_installed）の後処理と出力。標識を削除し、退避した CLI の削除を試み、
// 空の <Work> を削除する。
func finishUninstall(p places, name, outcome string, hook json.RawMessage) *UninstallResult {
	_ = removeFile(p.marker)
	// 動作中の差し替えが外した前の版の残存物（<Plug-Ins>/<name>/ が無いため不要。遵守事項 9）。
	_ = removeAll(p.liveOld)
	left := cleanOldCLIs(p.old)
	removeEmptyWork(p)
	return &UninstallResult{Outcome: outcome, Name: name, Hook: hook, Remaining: installedIn(p.plugins), Left: left}
}

// removeEmptyWork は、<Work> に staging / old の空のディレクトリしか無ければ、<Work> ごと削除する。
// staging / old は空のディレクトリの場合のみ削除し、<Work> は空になった場合のみ削除される
// （removeFile の os.Remove は空でないディレクトリを削除しない）。
func removeEmptyWork(p places) {
	for _, dir := range []string{p.staging, p.old} {
		if entries, err := os.ReadDir(dir); err == nil && len(entries) == 0 {
			_ = removeFile(dir)
		}
	}
	_ = removeFile(p.work)
}

// installedIn は、<Plug-Ins> の直下で、名前の一致する記録のあるフォルダの名前を、
// 名前の昇順（os.ReadDir の順序）で返す。
func installedIn(plugins string) []string {
	names := []string{}
	entries, err := os.ReadDir(plugins)
	if err != nil {
		return names
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if record, err := readRecord(filepath.Join(plugins, entry.Name())); err == nil && record.Name == entry.Name() {
			names = append(names, entry.Name())
		}
	}
	return names
}
