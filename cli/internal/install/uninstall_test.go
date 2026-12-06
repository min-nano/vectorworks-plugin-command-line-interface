package install

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/edition"
)

func TestUninstall(t *testing.T) {
	h := newHarness(t)
	h.installCLI()
	h.mustInstall(release{name: "demo", tag: "d1"})
	result, err := Uninstall(h.options(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	if result.Outcome != outcomeUninstalled || string(result.Hook) != `{"ran":"uninstall"}` ||
		!reflect.DeepEqual(result.Remaining, []string{"cli"}) || len(result.Left) != 0 {
		t.Fatalf("%+v", result)
	}
	if exists(filepath.Join(h.plugins, "demo")) || exists(filepath.Join(h.work, "old", "demo")) ||
		exists(filepath.Join(h.work, "old", "demo.uninstalling")) {
		t.Fatal("left something")
	}
	// 記録のフックを、移動先で実行する。
	runs := h.hookRuns("demo")
	last := runs[len(runs)-1]
	old := filepath.Join(h.work, "old", "demo")
	if last.Env[edition.EnvPrefix+"HOOK_PLUGIN_DIR"] != old || last.Env[edition.EnvPrefix+"HOOK_INSTALL_DIR"] != filepath.Join(h.plugins, "demo") ||
		last.Env[edition.EnvPrefix+"HOOK_TAG"] != "d1" || last.Env[edition.EnvPrefix+"HOOK_PREVIOUS_TAG"] != "" || !strings.HasSuffix(last.Dir, "demo") {
		t.Fatalf("%+v", last)
	}
	again, err := Uninstall(h.options(), "demo")
	if err != nil || again.Outcome != outcomeNotInstalled {
		t.Fatalf("%+v %v", again, err)
	}
}

// uninstall cli の後、<Work> に空の staging / old しか無ければ <Work> も削除する。
// remaining はいずれの名前でも出力する。
func TestUninstallCLIRemovesTheWorkFolder(t *testing.T) {
	h := newHarness(t)
	h.installCLI()
	result, err := Uninstall(h.options(), "cli")
	if err != nil || result.Outcome != outcomeUninstalled || len(result.Remaining) != 0 {
		t.Fatalf("%+v %v", result, err)
	}
	if exists(h.work) {
		t.Fatal("left the work folder")
	}
}

func TestUninstallWhileRunning(t *testing.T) {
	h := newHarness(t)
	h.installCLI()
	h.holdLock()
	before := snapshot(t, h.plugins)
	result, err := Uninstall(h.options(), "cli")
	if !errors.Is(err, ErrRunning) || result.Outcome != outcomeRunning {
		t.Fatalf("%+v %v", result, err)
	}
	sameSnapshot(t, before, snapshot(t, h.plugins))
}

// 安全弁: 記録が無い・名前が異なる・モジュールが無いフォルダは削除しない。
func TestUninstallRefusesForeignFolders(t *testing.T) {
	for name, prepare := range map[string]func(t *testing.T, dir string){
		"no record": func(t *testing.T, dir string) { os.Remove(filepath.Join(dir, RecordFile)) },
		"name": func(t *testing.T, dir string) {
			rewriteRecord(t, filepath.Join(dir, RecordFile), func(r *Record) { r.Name = "other" })
		},
		"module": func(t *testing.T, dir string) { os.RemoveAll(filepath.Join(dir, "demo.vwlibrary")) },
		"module path": func(t *testing.T, dir string) {
			rewriteRecord(t, filepath.Join(dir, RecordFile), func(r *Record) { r.Module = "../cli/cli.vwlibrary" })
		},
		// . と記録そのものは、常に存在するため module とみなさない。
		"module dot": func(t *testing.T, dir string) {
			rewriteRecord(t, filepath.Join(dir, RecordFile), func(r *Record) { r.Module = "." })
		},
		"module record": func(t *testing.T, dir string) {
			rewriteRecord(t, filepath.Join(dir, RecordFile), func(r *Record) { r.Module = RecordFile })
		},
		// 記録のあるフォルダ（作業用の複製など）を指すシンボリックリンクも、install と同様に
		// 拒否する。
		"symbolic link": func(t *testing.T, dir string) {
			real := filepath.Join(t.TempDir(), "demo")
			if err := os.CopyFS(real, os.DirFS(dir)); err != nil {
				t.Fatal(err)
			}
			os.RemoveAll(dir)
			if err := os.Symlink(real, dir); err != nil {
				t.Skip("cannot make a symbolic link here:", err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			h.installCLI()
			h.mustInstall(release{name: "demo", tag: "d1"})
			prepare(t, filepath.Join(h.plugins, "demo"))
			before := snapshot(t, h.plugins)
			if _, err := Uninstall(h.options(), "demo"); err == nil {
				t.Fatal("should fail")
			}
			sameSnapshot(t, before, snapshot(t, h.plugins))
			if len(h.hookRuns("demo")) != 1 {
				t.Fatal("ran the uninstall hook")
			}
		})
	}
}

// フォルダを移動できなければ、フックを実行せず、何も変更しない。
func TestUninstallRenameFailure(t *testing.T) {
	h := newHarness(t)
	h.installCLI()
	failRename(t, filepath.Join(h.plugins, "cli"), "")
	before := snapshot(t, h.plugins)
	if _, err := Uninstall(h.options(), "cli"); err == nil || !strings.Contains(err.Error(), "current directory") {
		t.Fatal(err)
	}
	sameSnapshot(t, before, snapshot(t, h.plugins))
	if len(h.hookRuns("cli")) != 1 || exists(filepath.Join(h.work, "old", "cli.uninstalling")) {
		t.Fatal("ran the hook or left the marker")
	}
}

// フックが失敗したら、フォルダを復元し、標識を削除する。
func TestUninstallHookFailureRestores(t *testing.T) {
	h := newHarness(t)
	h.mustInstall(release{name: "cli", tag: "c1", uninstall: &hookPlan{Exit: 1}})
	before := snapshot(t, h.plugins)
	if _, err := Uninstall(h.options(), "cli"); err == nil {
		t.Fatal("should fail")
	}
	sameSnapshot(t, before, snapshot(t, h.plugins))
	if exists(filepath.Join(h.work, "old", "cli.uninstalling")) || exists(filepath.Join(h.work, "old", "cli")) {
		t.Fatal("left the marker or old")
	}
}

// 手順 3 の後で停止した uninstall: 標識があれば手順 4 から続行し、標識が無ければ拒否する。
func TestUninstallResumes(t *testing.T) {
	h := newHarness(t)
	h.installCLI()
	h.mustInstall(release{name: "demo", tag: "d1"})
	old := filepath.Join(h.work, "old", "demo")
	marker := filepath.Join(h.work, "old", "demo.uninstalling")
	if err := os.Rename(filepath.Join(h.plugins, "demo"), old); err != nil {
		t.Fatal(err)
	}
	// 標識が無ければ、戻してから再実行することを案内する（手作業で削除すると、uninstall のフックが実行されない）。
	if _, err := Uninstall(h.options(), "demo"); err == nil || !strings.Contains(err.Error(), old) ||
		!strings.Contains(err.Error(), "move it back") {
		t.Fatalf("without the marker: %v", err)
	}
	if !exists(old) {
		t.Fatal("removed old without the marker")
	}
	os.WriteFile(marker, nil, 0o600)
	result, err := Uninstall(h.options(), "demo")
	if err != nil || result.Outcome != outcomeUninstalled || exists(old) || exists(marker) {
		t.Fatalf("%+v %v", result, err)
	}
	if runs := h.hookRuns("demo"); runs[len(runs)-1].Env[edition.EnvPrefix+"HOOK_PLUGIN_DIR"] != old {
		t.Fatalf("%+v", runs)
	}
}

// <Plug-Ins>/<name>/ が無く、old の記録が正しくなければ、標識があっても続行せず、戻すことも案内しない
// （戻しても安全弁が拒否する）。削除することのみを案内し、何も変更しない。
func TestUninstallLeftoverWithoutRecord(t *testing.T) {
	h := newHarness(t)
	h.installCLI()
	h.mustInstall(release{name: "demo", tag: "d1"})
	old := filepath.Join(h.work, "old", "demo")
	marker := filepath.Join(h.work, "old", "demo.uninstalling")
	if err := os.Rename(filepath.Join(h.plugins, "demo"), old); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, RecordFile), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, withMarker := range []bool{false, true} {
		if withMarker {
			if err := os.WriteFile(marker, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		_, err := Uninstall(h.options(), "demo")
		if err == nil || !strings.Contains(err.Error(), "delete it") || strings.Contains(err.Error(), "move it back") {
			t.Fatalf("marker %v: %v", withMarker, err)
		}
		if !exists(filepath.Join(old, "version.txt")) || exists(filepath.Join(h.plugins, "demo")) {
			t.Fatal("changed something")
		}
	}
}

// old の記録を読み取れなければ（存在しないことを除く）、記録が誤っているとは判断せず、削除を案内せずに
// 再実行を案内する。読み取れない記録は、記録の場所をディレクトリとして再現する（権限は root で無効のため）。
func TestUninstallLeftoverWithUnreadableRecord(t *testing.T) {
	h := newHarness(t)
	h.installCLI()
	h.mustInstall(release{name: "demo", tag: "d1"})
	old := filepath.Join(h.work, "old", "demo")
	if err := os.Rename(filepath.Join(h.plugins, "demo"), old); err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(old, RecordFile)
	if err := os.Remove(record); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(record, 0o700); err != nil {
		t.Fatal(err)
	}
	_, err := Uninstall(h.options(), "demo")
	if err == nil || !strings.Contains(err.Error(), "cannot check") || strings.Contains(err.Error(), "delete it") {
		t.Fatal(err)
	}
	if !exists(filepath.Join(old, "version.txt")) || exists(filepath.Join(h.plugins, "demo")) {
		t.Fatal("changed something")
	}
}

// 続きから実行された回でフックが失敗しても、<Plug-Ins> へ復元しない（一部のみ残存したフォルダである
// 可能性がある）。
func TestUninstallResumedHookFailureDoesNotRestore(t *testing.T) {
	h := newHarness(t)
	h.installCLI()
	h.mustInstall(release{name: "demo", tag: "d1", uninstall: &hookPlan{Exit: 1}})
	old := filepath.Join(h.work, "old", "demo")
	marker := filepath.Join(h.work, "old", "demo.uninstalling")
	os.Rename(filepath.Join(h.plugins, "demo"), old)
	os.WriteFile(marker, nil, 0o600)
	if _, err := Uninstall(h.options(), "demo"); err == nil || !strings.Contains(err.Error(), old) {
		t.Fatal(err)
	}
	if exists(filepath.Join(h.plugins, "demo")) || !exists(old) || !exists(marker) {
		t.Fatal("should leave old and the marker as they are")
	}
}

// 以前の回の残存物の old/<name>/ があれば、uninstall は削除せずに拒否する（遵守事項 9。install の
// フックが失敗して Vectorworks が起動した場合の以前の版である可能性がある）。
func TestUninstallRefusesLeftoverOld(t *testing.T) {
	h := newHarness(t)
	h.installCLI()
	h.mustInstall(release{name: "demo", tag: "d1"})
	old := filepath.Join(h.work, "old", "demo")
	copyDir(t, filepath.Join(h.plugins, "demo"), old)
	before := snapshot(t, h.plugins)
	if _, err := Uninstall(h.options(), "demo"); err == nil || !strings.Contains(err.Error(), old) {
		t.Fatal(err)
	}
	sameSnapshot(t, before, snapshot(t, h.plugins))
	if !exists(filepath.Join(old, "version.txt")) || exists(filepath.Join(h.work, "old", "demo.uninstalling")) {
		t.Fatal("removed old or left the marker")
	}
}

// 名前のフォルダが無く、標識のみが残存していれば、インストールされていない（標識は削除する）。
func TestUninstallStaleMarker(t *testing.T) {
	h := newHarness(t)
	h.installCLI()
	marker := filepath.Join(h.work, "old", "demo.uninstalling")
	os.MkdirAll(filepath.Dir(marker), 0o700)
	os.WriteFile(marker, nil, 0o600)
	result, err := Uninstall(h.options(), "demo")
	if err != nil || result.Outcome != outcomeNotInstalled || !reflect.DeepEqual(result.Remaining, []string{"cli"}) || exists(marker) {
		t.Fatalf("%+v %v", result, err)
	}
}

// インストールされていなくても、以前の回が残置した退避した CLI・構築の場所・空の <Work> を、
// アンインストールした場合と同様に整理する。
func TestUninstallNotInstalledCleansUp(t *testing.T) {
	h := newHarness(t)
	moved := filepath.Join(h.work, "old", oldCLIName+"20260101T000000.000000000")
	os.MkdirAll(filepath.Dir(moved), 0o700)
	os.WriteFile(moved, nil, 0o700)
	os.MkdirAll(filepath.Join(h.work, "staging", "cli"), 0o700)
	result, err := Uninstall(h.options(), "cli")
	if err != nil || result.Outcome != outcomeNotInstalled || len(result.Left) != 0 || exists(moved) || exists(h.work) {
		t.Fatalf("%+v %v", result, err)
	}
}

// 実行中の CLI がアンインストールするフォルダの中にあれば（インストールした cli の vw2026 で
// uninstall cli）、何も変更せずに RunsInsideError で拒否する（フォルダの外の CLI、初回スクリプトで
// アンインストールする）。リンクを経由して実行しても同様。
func TestUninstallFromInsideTheFolder(t *testing.T) {
	h := newHarness(t)
	h.installCLI()
	before := snapshot(t, h.plugins)
	o := h.options()
	o.Executable = filepath.Join(h.plugins, "cli", "bin", edition.Command)
	_, err := Uninstall(o, "cli")
	var inside *RunsInsideError
	if !errors.As(err, &inside) || inside.Tag != "c1" || !strings.Contains(err.Error(), "nothing is removed") {
		t.Fatal(err)
	}
	sameSnapshot(t, before, snapshot(t, h.plugins))
	if len(h.hookRuns("cli")) != 1 || exists(filepath.Join(h.work, "old", "cli.uninstalling")) {
		t.Fatal("ran the hook or left the marker")
	}
	// フォルダの外の CLI ならばアンインストールできる。
	o.Executable = filepath.Join(h.tmp, "elsewhere", edition.Command)
	if result, err := Uninstall(o, "cli"); err != nil || result.Outcome != outcomeUninstalled {
		t.Fatalf("%+v %v", result, err)
	}
}
