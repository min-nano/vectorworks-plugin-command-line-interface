package install

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/edition"
	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/registry"
)

// 動作中の差し替え（install --live）。殻と本体に分割されたプラグインで、記録とマニフェストの live が
// 一致すれば、Vectorworks の動作中に live.paths のみを名前の変更で差し替える
// （docs/plugin/install-and-update.md「動作中の差し替え（--live）」）。殻・フック・他のファイルは変更せず、
// フックも実行しない。この経路は Vectorworks が動作しているか否かに依存せず、途中で起動・終了しても
// 破損しない（殻を変更しないため）。

// notLive は、動作中には差し替えられない理由を付けた ErrRunning（Vectorworks を終了すれば通常の置換で
// インストールできる）。
func notLive(format string, args ...any) error {
	return fmt.Errorf("%w; it cannot be updated while Vectorworks runs, as "+format, append([]any{ErrRunning}, args...)...)
}

// liveReason は、インストールされている版 installed を、新しい版の asset へ動作中に差し替えられない理由
// （差し替えられれば空）。記録とマニフェストのみで決定する（install --check の live もこれで決定する）。
func liveReason(dest string, installed *Record, asset registry.Asset, target string) string {
	switch {
	case installed == nil:
		return "it is not installed (a live update replaces part of an installed plug-in)"
	case installed.Target != target:
		return "it is installed for another target"
	case installed.HookPending:
		return "the install hook of the installed version has not succeeded"
	case !installed.moduleExists(dest):
		return fmt.Sprintf("its module %s is missing", installed.Module)
	case asset.Live == nil:
		return "the new version declares no live in its manifest"
	case installed.Live == nil:
		return "the installed version declares no live"
	case installed.Live.Shell != asset.Live.Shell:
		return fmt.Sprintf("its shell differs (%s, then %s)", installed.Live.Shell, asset.Live.Shell)
	case !installed.Live.SamePaths(asset.Live):
		return "its live.paths differ"
	}
	return ""
}

// installLive は、Vectorworks の動作中に live.paths を差し替える（install の --live。Vectorworks が
// 動作していると判明した後にのみ呼び出す）。差し替えられなければ、何も変更せずに理由を付けた ErrRunning
// を返す。upToDate は、インストールされている版と同じタグ（とターゲット）であるか。
func (o *Options) installLive(p places, name string, result *InstallResult, installed *Record,
	asset registry.Asset, upToDate bool,
) (*InstallResult, error) {
	if installed == nil {
		return result, notLive("%s is not installed (a live update replaces part of an installed plug-in)", name)
	}
	if upToDate {
		// 同じタグならば、差し替えるものは無い。フックは Vectorworks の停止中にのみ実行するため、
		// 実行しない（インストールを完了していない版は、終了してから同じタグの install で完了する）。
		if installed.HookPending {
			return result, notLive("the install hook of the installed version has not succeeded")
		}
		result.Outcome = outcomeUpToDate
		return result, nil
	}
	if reason := liveReason(p.dest, installed, asset, o.Target); reason != "" {
		return result, notLive("%s", reason)
	}
	again := installCommand(name, result.Tag) + " --live"
	// 停止した install・uninstall の残存物があれば差し替えない（その続きは Vectorworks の停止中に行う）。
	oldThere, err := present(p.oldDir)
	if err != nil {
		return nil, checkError(p.oldDir, err, again)
	}
	if oldThere {
		return result, notLive("%s was left by an install or uninstall that stopped halfway", p.oldDir)
	}
	liveThere, err := present(p.liveOld)
	if err != nil {
		return nil, checkError(p.liveOld, err, again)
	}
	if liveThere {
		if installed.LivePending != "" {
			// 途中で停止した差し替えの、前の版の唯一の写しかもしれない。
			return result, notLive("%s was left by a live update that stopped halfway (it may hold the only copy of "+
				"the previous parts); quit Vectorworks, then run %s to replace the whole folder", p.liveOld,
				installCommand(name, result.Tag))
		}
		// 完了した差し替えの後処理のみが失敗したもの（記録に live_pending が無い）。
		if err := removeAll(p.liveOld); err != nil {
			return nil, fmt.Errorf("cannot delete %s, left by an earlier live update (%v); nothing is changed, run %s again",
				p.liveOld, err, again)
		}
	}
	for _, dir := range []string{p.staging, p.old} {
		if err := mkdirAllSynced(dir, 0o700); err != nil {
			return nil, err
		}
	}
	if err := removeStaging(p); err != nil {
		return nil, err
	}
	record, err := o.assemble(p, name, installed.Registry, result.Tag, asset)
	if err == nil && record.Module != installed.Module {
		err = notLive("its module is renamed (%s, then %s)", installed.Module, record.Module)
	}
	if err == nil {
		err = livePlaces(p, installed)
	}
	if err != nil {
		_ = removeStaging(p)
		if errors.Is(err, ErrRunning) {
			return result, err
		}
		return nil, err
	}
	if err := o.swapLive(p, name, result.Tag, installed.Live.Paths, asset.Live, again); err != nil {
		return nil, err
	}
	result.Outcome = outcomeInstalled
	result.Live = true
	return result, nil
}

// livePlaces は、インストールされているフォルダで、live.paths の各パスが構築したものと同じ種類
// （ファイルかフォルダ）であり、途中の段が通常のフォルダであることを検証する。パスが無ければ、途中で
// 停止した差し替えの続き（live_pending）の場合のみ許容する。
func livePlaces(p places, installed *Record) error {
	for _, rel := range installed.Live.Paths {
		// 途中の段（殻の側）は、リンクでない通常のフォルダであること（リンクを経由して外へ移動しない）。
		parent := p.dest
		segments := strings.Split(rel, "/")
		for _, segment := range segments[:len(segments)-1] {
			parent = filepath.Join(parent, segment)
			info, err := lstat(parent)
			if err != nil || info.Mode().Type() != os.ModeDir {
				return notLive("%s is not a plain folder", parent)
			}
		}
		staged, err := lstat(filepath.Join(p.stageDir, filepath.FromSlash(rel)))
		if err != nil {
			return err
		}
		path := filepath.Join(p.dest, filepath.FromSlash(rel))
		info, err := lstat(path)
		switch {
		case errors.Is(err, os.ErrNotExist) && installed.LivePending != "":
			continue
		case errors.Is(err, os.ErrNotExist):
			return notLive("%s is missing", path)
		case err != nil:
			return fmt.Errorf("cannot check %s (%w); nothing is changed", path, err)
		case info.Mode().Type() != staged.Mode().Type():
			return notLive("%s is not of the same kind (a file or a folder) as in the new version", path)
		}
	}
	return nil
}

// swapLive は、記録に live_pending を書き込んでから、外す（記録の paths の逆の順に <Work>/old/<name>.live/
// へ）・載せる（新しい版の paths の順に構築の場所から）を名前の変更で行い、記録を新しいタグにする。古い版と
// 新しい版が同時に並ぶ瞬間を作らない。途中で失敗したら逆の順に戻す。
func (o *Options) swapLive(p places, name, tag string, oldPaths []string, live *registry.Live, again string) error {
	// 一時ファイルは構築の場所（新しい版を置いている。clearHookPending と同じ理由）に書き込む。
	write := func(path string, data []byte) error { return replaceFile(path, p.stageDir, data) }
	// 前の記録の live_pending（停止した差し替えの続きであれば、その値）を保持し、戻す場合はそれに戻す
	// （除去すると、前の差し替えの途中の状態のフォルダを、記録が完了した前のタグと示してしまう）。
	var previousPending json.RawMessage
	err := editRecord(p.dest, func(fields map[string]json.RawMessage) bool {
		previousPending = fields["live_pending"]
		fields["live_pending"] = rawJSON(tag)
		return true
	}, write)
	if err != nil {
		_ = removeStaging(p)
		return fmt.Errorf("cannot write the record in %s (%v); nothing is changed, run %s again", p.dest, err, again)
	}
	var moved, placed []string
	undo := func(cause error) error {
		for i := len(placed) - 1; i >= 0; i-- {
			from, to := filepath.Join(p.dest, filepath.FromSlash(placed[i])), filepath.Join(p.stageDir, filepath.FromSlash(placed[i]))
			if err := rename(from, to); err != nil {
				return stuckLive(p, name, tag, cause, err)
			}
		}
		for i := len(moved) - 1; i >= 0; i-- {
			from, to := filepath.Join(p.liveOld, filepath.FromSlash(moved[i])), filepath.Join(p.dest, filepath.FromSlash(moved[i]))
			if err := rename(from, to); err != nil {
				return stuckLive(p, name, tag, cause, err)
			}
		}
		syncMoves(p.dest, p.old, p.staging)
		// 記録を戻してから構築の場所を削除する（一時ファイルを構築の場所に書き込むため）。
		err := editRecord(p.dest, func(fields map[string]json.RawMessage) bool {
			if previousPending != nil {
				fields["live_pending"] = previousPending
			} else {
				delete(fields, "live_pending")
			}
			return true
		}, write)
		_ = removeStaging(p)
		_ = removeAll(p.liveOld)
		if err != nil {
			return fmt.Errorf("%w; the previous parts are put back, but the record cannot be restored (%v): "+
				"run %s again", cause, err, again)
		}
		return fmt.Errorf("%w; the previous state is restored", cause)
	}
	for i := len(oldPaths) - 1; i >= 0; i-- {
		rel := oldPaths[i]
		from, to := filepath.Join(p.dest, filepath.FromSlash(rel)), filepath.Join(p.liveOld, filepath.FromSlash(rel))
		there, err := present(from)
		if err != nil {
			return undo(checkError(from, err, again))
		}
		if !there {
			continue
		}
		if err := mkdirAllSynced(filepath.Dir(to), 0o700); err != nil {
			return undo(err)
		}
		if err := rename(from, to); err != nil {
			return undo(renameError(from, err, again))
		}
		moved = append(moved, rel)
	}
	syncMoves(p.old, p.dest)
	for _, rel := range live.Paths {
		from, to := filepath.Join(p.stageDir, filepath.FromSlash(rel)), filepath.Join(p.dest, filepath.FromSlash(rel))
		if err := rename(from, to); err != nil {
			return undo(fmt.Errorf("cannot put %s into %s: %w", from, to, err))
		}
		placed = append(placed, rel)
	}
	syncMoves(p.dest, p.staging)
	// 記録を新しいタグにし、paths を新しい版の順とする（次の差し替えで外す順の元になる）。
	err = editRecord(p.dest, func(fields map[string]json.RawMessage) bool {
		fields["tag"] = rawJSON(tag)
		fields["live"] = rawJSON(live)
		delete(fields, "live_pending")
		return true
	}, write)
	// 外した前の版は、記録を更新できなくても削除する（新しい版は載っており、記録の live_pending が残れば、
	// 次の install --live が続きとして載せ直す）。
	_ = removeStaging(p)
	if removeErr := removeAll(p.liveOld); removeErr != nil {
		fmt.Fprintf(o.stderr(), edition.Command+": cannot delete %s yet (%v); the next install of %s deletes it\n",
			p.liveOld, removeErr, name)
	}
	if err != nil {
		return fmt.Errorf("the new parts of %s are in place, but the record in %s cannot be updated (%v); run %s again",
			name, p.dest, err, again)
	}
	return nil
}

// stuckLive は、差し替えを戻す途中で名前を変更できなかった場合の誤り。記録の live_pending は残るため、
// Vectorworks を終了してから通常の置換でフォルダ全体を新しい版にする（後処理が <Work>/old/<name>.live/ も
// 削除する）。
func stuckLive(p places, name, tag string, cause, err error) error {
	return fmt.Errorf("%w; it cannot be put back either (%v), so the parts of %s are partly replaced (the previous ones "+
		"are in %s): quit Vectorworks, then run %s to replace the whole folder", cause, err, name, p.liveOld,
		installCommand(name, tag))
}
