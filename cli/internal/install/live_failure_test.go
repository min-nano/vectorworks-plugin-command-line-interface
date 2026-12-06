package install

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/registry"
)

// 動作中の差し替え（install --live）の、記録の状態による拒否と、OS の失敗（ファイルの操作を差し替えて起こす）。

// liveSetup は、demo の t1 をインストールし、Vectorworks を起動し（ロックを取得し）、t2 を公開した状態にする。
// paths は live.paths（nil なら liveRelease の既定）。
func liveSetup(t *testing.T, paths []string) *harness {
	t.Helper()
	h := newHarness(t)
	h.installCLI()
	h.mustInstall(h.liveRelease("t1", "s1", paths))
	h.holdLock()
	h.publish(h.liveRelease("t2", "s1", paths))
	return h
}

// editDemoRecord は、<Plug-Ins>/demo/ の記録を edit で書き換える（記録の状態を作るため）。
func (h *harness) editDemoRecord(edit func(fields map[string]json.RawMessage)) {
	h.t.Helper()
	dir := filepath.Join(h.plugins, "demo")
	err := editRecord(dir, func(fields map[string]json.RawMessage) bool {
		edit(fields)
		return true
	}, func(path string, data []byte) error { return replaceFile(path, dir, data) })
	if err != nil {
		h.t.Fatal(err)
	}
}

// failRecordWriteFrom は、<Plug-Ins>/demo/ の記録の n 回目以降の書き換えを失敗させる（それより前の書き換えは
// 通す）。一時ファイルは構築の場所に書き込まれ、構築の際の記録の書き込みと場所も名前も同じであるため、書き込む
// 内容で区別する（構築の際は hook_pending を含み、書き換えは含まない。failRecordWrite と同じ）。
// 返す関数で途中でも元に戻せる。
func failRecordWriteFrom(t *testing.T, h *harness, n int) (restore func()) {
	t.Helper()
	prefix := filepath.Join(h.work, "staging", "demo", RecordFile) + ".new-"
	count := 0
	original := writeFile
	return swap(t, &writeFile, func(path string, data []byte, perm fs.FileMode) error {
		if strings.HasPrefix(path, prefix) && !strings.Contains(string(data), "hook_pending") {
			count++
			if count >= n {
				return errInjected
			}
		}
		return original(path, data, perm)
	})
}

// pending は、<Plug-Ins>/demo/ の記録に live_pending があるか（差し替えを始めた後か）。
func (h *harness) pending() bool {
	data, err := os.ReadFile(filepath.Join(h.plugins, "demo", RecordFile))
	return err == nil && strings.Contains(string(data), "live_pending")
}

// 記録が差し替えの条件を満たさなければ、何も変更せずに理由を付けて vectorworks_running とする。
func TestLiveInstallRefusedByTheRecord(t *testing.T) {
	for name, c := range map[string]struct {
		prepare func(h *harness)
		tag     string
		want    string
	}{
		"another target": {
			prepare: func(h *harness) {
				h.editDemoRecord(func(fields map[string]json.RawMessage) { fields["target"] = rawJSON("elsewhere") })
			},
			tag:  "t2",
			want: "another target",
		},
		"no module": {
			prepare: func(h *harness) { os.RemoveAll(filepath.Join(h.plugins, "demo", "demo.vwlibrary")) },
			tag:     "t2",
			want:    "is missing",
		},
		"no live in the installed version": {
			prepare: func(h *harness) {
				h.editDemoRecord(func(fields map[string]json.RawMessage) { delete(fields, "live") })
			},
			tag:  "t2",
			want: "installed version declares no live",
		},
		"the same tag whose hook has not succeeded": {
			prepare: func(h *harness) {
				h.editDemoRecord(func(fields map[string]json.RawMessage) { fields["hook_pending"] = rawJSON(true) })
			},
			tag:  "t1",
			want: "has not succeeded",
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := liveSetup(t, nil)
			c.prepare(h)
			before := snapshot(t, h.plugins)
			result, err := Install(h.liveOptions(), "demo", c.tag, false)
			if !errors.Is(err, ErrRunning) || result == nil || !strings.Contains(result.Message, c.want) {
				t.Fatalf("%+v %v", result, err)
			}
			sameSnapshot(t, before, snapshot(t, h.plugins))
		})
	}
}

// 差し替える前に、確認・準備ができなければ、何も変更せずに失敗とする。
func TestLiveInstallFailsBeforeSwapping(t *testing.T) {
	for name, c := range map[string]struct {
		inject func(t *testing.T, h *harness)
		want   string
	}{
		"old cannot be checked": {
			inject: func(t *testing.T, h *harness) { failLstat(t, filepath.Join(h.work, "old", "demo")) },
			want:   "cannot check",
		},
		"the leftover cannot be checked": {
			inject: func(t *testing.T, h *harness) { failLstat(t, filepath.Join(h.work, "old", "demo.live")) },
			want:   "cannot check",
		},
		"the leftover cannot be deleted": {
			inject: func(t *testing.T, h *harness) {
				if err := os.MkdirAll(filepath.Join(h.work, "old", "demo.live", "payload"), 0o700); err != nil {
					t.Fatal(err)
				}
				failRemoveAll(t, filepath.Join(h.work, "old", "demo.live"))
			},
			want: "left by an earlier live update",
		},
		"staging cannot be made": {
			inject: func(t *testing.T, h *harness) { failMkdirAll(t, filepath.Join(h.work, "staging")) },
			want:   errInjected.Error(),
		},
		"staging cannot be emptied": {
			inject: func(t *testing.T, h *harness) { failRemoveAll(t, filepath.Join(h.work, "staging", "demo")) },
			want:   errInjected.Error(),
		},
		"a staged part cannot be checked": {
			inject: func(t *testing.T, h *harness) {
				failLstat(t, filepath.Join(h.work, "staging", "demo", "catalog.txt"))
			},
			want: errInjected.Error(),
		},
		"a part cannot be checked": {
			inject: func(t *testing.T, h *harness) { failLstat(t, filepath.Join(h.plugins, "demo", "catalog.txt")) },
			want:   "cannot check",
		},
		"the record cannot be written": {
			inject: func(t *testing.T, h *harness) { failRecordWrite(t, h, "demo") },
			want:   "nothing is changed",
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := liveSetup(t, nil)
			c.inject(t, h)
			before := snapshot(t, h.plugins)
			if _, err := Install(h.liveOptions(), "demo", "t2", false); err == nil || errors.Is(err, ErrRunning) ||
				!strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), errInjected.Error()) {
				t.Fatal(err)
			}
			sameSnapshot(t, before, snapshot(t, h.plugins))
			if exists(filepath.Join(h.work, "staging", "demo")) {
				t.Error("staging is left")
			}
		})
	}
}

// 外す途中で失敗したら、外したものを戻し、記録の live_pending も除去する。
func TestLiveInstallUndoWhileMovingOut(t *testing.T) {
	for name, inject := range map[string]func(t *testing.T, h *harness){
		"a part cannot be checked": func(t *testing.T, h *harness) {
			failLstatWhen(t, filepath.Join(h.plugins, "demo", "catalog.txt"), h.pending)
		},
		"the folder for the previous parts cannot be made": func(t *testing.T, h *harness) {
			failMkdirAll(t, filepath.Join(h.work, "old", "demo.live"))
		},
		// catalog.txt を外した後で、payload を外せない。
		"a part cannot be moved out": func(t *testing.T, h *harness) {
			failRename(t, filepath.Join(h.plugins, "demo", "payload"), "")
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := liveSetup(t, nil)
			before := snapshot(t, h.plugins)
			inject(t, h)
			if _, err := Install(h.liveOptions(), "demo", "t2", false); err == nil ||
				!strings.Contains(err.Error(), errInjected.Error()) || !strings.Contains(err.Error(), "restored") {
				t.Fatal(err)
			}
			sameSnapshot(t, before, snapshot(t, h.plugins))
			if exists(filepath.Join(h.work, "old", "demo.live")) || exists(filepath.Join(h.work, "staging", "demo")) {
				t.Error("left something in the work folder")
			}
		})
	}
}

// failPlacingCatalog は、新しい catalog.txt を載せることを失敗させる（payload を載せた後）。返す関数で途中でも
// 元に戻せる。
func failPlacingCatalog(t *testing.T) (restore func()) {
	t.Helper()
	return renameWhen(t, func(from, to string) error {
		if strings.Contains(from, filepath.Join("staging", "demo", "catalog.txt")) {
			return errInjected
		}
		return nil
	})
}

// 戻した後で記録の live_pending を除去できなければ、再度実行するよう示し、次の --live が続きとして差し替える。
func TestLiveInstallUndoCannotRestoreTheRecord(t *testing.T) {
	h := liveSetup(t, nil)
	restoreRename := failPlacingCatalog(t)
	restoreWrite := failRecordWriteFrom(t, h, 2)
	_, err := Install(h.liveOptions(), "demo", "t2", false)
	if err == nil || !strings.Contains(err.Error(), "cannot be restored") || !strings.Contains(err.Error(), "--live") {
		t.Fatal(err)
	}
	if h.demoFile("catalog.txt") != "catalog t1" || h.demoFile("payload/body.vwpayload") != "payload t1" ||
		h.demoRecord().LivePending != "t2" {
		t.Fatal("the previous parts should be back, with live_pending left")
	}
	// 後から差し替えたものから戻す（swap の制約）。
	restoreWrite()
	restoreRename()
	if result, err := Install(h.liveOptions(), "demo", "t2", false); err != nil || !result.Live {
		t.Fatalf("%+v %v", result, err)
	}
	if record := h.demoRecord(); record.Tag != "t2" || record.LivePending != "" || h.demoFile("catalog.txt") != "catalog t2" {
		t.Errorf("not finished: %+v", record)
	}
}

// 載せたものを戻せなければ、live_pending を残し、Vectorworks を終了してフォルダ全体を差し替えるよう示す。
func TestLiveInstallCannotTakeBackAPlacedPart(t *testing.T) {
	h := liveSetup(t, nil)
	placed := filepath.Join(h.plugins, "demo", "payload")
	renameWhen(t, func(from, to string) error {
		// payload は外せるが、載せた payload を構築の場所へ戻せない。
		if strings.Contains(from, filepath.Join("staging", "demo", "catalog.txt")) ||
			(from == placed && strings.Contains(to, "staging")) {
			return errInjected
		}
		return nil
	})
	if _, err := Install(h.liveOptions(), "demo", "t2", false); err == nil || !strings.Contains(err.Error(), "partly replaced") {
		t.Fatal(err)
	}
	if h.demoRecord().LivePending != "t2" || !exists(filepath.Join(h.work, "old", "demo.live")) {
		t.Error("live_pending and the previous parts should be left")
	}
}

// 差し替えた後で外した前の版を削除できなければ、成功とし、次の install が削除すると通知する。
func TestLiveInstallCannotDeleteThePreviousParts(t *testing.T) {
	h := liveSetup(t, nil)
	failRemoveAll(t, filepath.Join(h.work, "old", "demo.live"))
	o, stderr := h.capturing()
	o.Live = true
	if result, err := Install(o, "demo", "t2", false); err != nil || !result.Live {
		t.Fatalf("%+v %v", result, err)
	}
	if !strings.Contains(stderr.String(), "the next install of demo deletes it") {
		t.Errorf("stderr: %s", stderr.String())
	}
	if h.demoRecord().Tag != "t2" || h.demoFile("catalog.txt") != "catalog t2" {
		t.Error("not replaced")
	}
}

// 載せた後で記録を新しいタグにできなければ、再度実行するよう示し、次の --live が live_pending の続きとして
// 載せ直す。
func TestLiveInstallCannotUpdateTheRecord(t *testing.T) {
	h := liveSetup(t, nil)
	restore := failRecordWriteFrom(t, h, 2)
	_, err := Install(h.liveOptions(), "demo", "t2", false)
	if err == nil || !strings.Contains(err.Error(), "are in place") || !strings.Contains(err.Error(), "--live") {
		t.Fatal(err)
	}
	if record := h.demoRecord(); record.Tag != "t1" || record.LivePending != "t2" || h.demoFile("catalog.txt") != "catalog t2" {
		t.Fatalf("%+v", record)
	}
	if exists(filepath.Join(h.work, "old", "demo.live")) {
		t.Error("the previous parts are left")
	}
	restore()
	if result, err := Install(h.liveOptions(), "demo", "t2", false); err != nil || !result.Live {
		t.Fatalf("%+v %v", result, err)
	}
	if record := h.demoRecord(); record.Tag != "t2" || record.LivePending != "" {
		t.Errorf("not finished: %+v", record)
	}
}

// live.paths はフォルダの中のパスでもよい。途中の段が通常のフォルダでなければ差し替えない。
func TestLiveInstallNestedPath(t *testing.T) {
	paths := []string{"payload/body.vwpayload", "catalog.txt"}
	t.Run("replaced", func(t *testing.T) {
		h := liveSetup(t, paths)
		if result, err := Install(h.liveOptions(), "demo", "t2", false); err != nil || !result.Live {
			t.Fatalf("%+v %v", result, err)
		}
		if h.demoFile("payload/body.vwpayload") != "payload t2" || h.demoFile("payload/only-t1.txt") != "t1" {
			t.Error("only the declared path should be replaced")
		}
	})
	t.Run("not a plain folder", func(t *testing.T) {
		h := liveSetup(t, paths)
		failLstat(t, filepath.Join(h.plugins, "demo", "payload"))
		before := snapshot(t, h.plugins)
		result, err := Install(h.liveOptions(), "demo", "t2", false)
		if !errors.Is(err, ErrRunning) || !strings.Contains(result.Message, "not a plain folder") {
			t.Fatalf("%+v %v", result, err)
		}
		sameSnapshot(t, before, snapshot(t, h.plugins))
	})
}

// 記録が null ならば、書き換えずに失敗とする（読み取れない記録と同じ扱い）。
func TestEditRecordRefusesNull(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, RecordFile), []byte("null"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := editRecord(dir, func(map[string]json.RawMessage) bool {
		t.Error("edited a null record")
		return true
	}, func(string, []byte) error {
		t.Error("wrote a null record")
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "null") {
		t.Fatal(err)
	}
}

// live.paths の示すものがファイルでもフォルダでもなければ（zip はリンクを含めないが、構築の場所を
// 検証の後で変更された場合など）、インストールしない。
func TestCheckLiveRefusesALink(t *testing.T) {
	dir := t.TempDir()
	if err := os.Symlink("elsewhere", filepath.Join(dir, "payload")); err != nil {
		t.Skip("cannot make a link here:", err)
	}
	err := checkLive(dir, "demo.vwlibrary", &registry.Live{Shell: "s", Paths: []string{"payload"}})
	if err == nil || !strings.Contains(err.Error(), "neither a file nor a folder") {
		t.Fatal(err)
	}
}

// live.paths のフォルダの中を読み取れなければ、モジュールを含まないと確かめられないため、インストールしない。
func TestCheckLiveRefusesAnUnreadableFolder(t *testing.T) {
	dir := t.TempDir()
	inner := filepath.Join(dir, "payload", "inner")
	if err := os.MkdirAll(inner, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(inner, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(inner, 0o700) })
	if _, err := os.ReadDir(inner); err == nil {
		// 管理者（root）と Windows は、権限を外したフォルダも読み取れる。
		t.Skip("the folder is still readable here")
	}
	err := checkLive(dir, "demo.vwlibrary", &registry.Live{Shell: "s", Paths: []string{"payload"}})
	if err == nil || !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
}

// 停止した差し替えの続きの状態（live_pending がある）から別のタグへの差し替えを戻した場合は、記録の live_pending を
// 除去せずに前の値へ戻す（除去すると、前の差し替えの途中のフォルダを、記録が完了した前のタグと示してしまう）。
func TestLiveInstallUndoKeepsThePreviousPending(t *testing.T) {
	h := liveSetup(t, nil)
	restoreWrite := failRecordWriteFrom(t, h, 2)
	if _, err := Install(h.liveOptions(), "demo", "t2", false); err == nil {
		t.Fatal("the record update should fail")
	}
	restoreWrite()
	h.publish(h.liveRelease("t3", "s1", nil))
	restoreRename := failPlacingCatalog(t)
	_, err := Install(h.liveOptions(), "demo", "t3", false)
	restoreRename()
	if err == nil || !strings.Contains(err.Error(), "the previous state is restored") {
		t.Fatal(err)
	}
	if record := h.demoRecord(); record.Tag != "t1" || record.LivePending != "t2" || h.demoFile("catalog.txt") != "catalog t2" {
		t.Fatalf("%+v", record)
	}
	if result, err := Install(h.liveOptions(), "demo", "t2", false); err != nil || !result.Live {
		t.Fatalf("%+v %v", result, err)
	}
	if record := h.demoRecord(); record.Tag != "t2" || record.LivePending != "" {
		t.Errorf("not finished: %+v", record)
	}
}
