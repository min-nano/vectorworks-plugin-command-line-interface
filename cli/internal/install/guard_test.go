package install

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/edition"
)

// failLstat は、テストの間のみ at の lstat を失敗させる（権限・到達できない共有のため確認できない場合）。
func failLstat(t *testing.T, at string) {
	t.Helper()
	original := lstat
	swap(t, &lstat, func(path string) (fs.FileInfo, error) {
		if path == at {
			return nil, &fs.PathError{Op: "lstat", Path: path, Err: errInjected}
		}
		return original(path)
	})
}

// 中断した uninstall の標識を削除できなければ（ウイルス対策ソフトが開いている場合など）、標識を残置したまま差し替えへ
// 進まず、何も変更しない（差し替えの途中で停止すると、次の uninstall が唯一残存した old/<name>/ を削除しうるため）。
func TestInstallCannotDeleteAStaleMarker(t *testing.T) {
	h := newHarness(t)
	h.mustInstall(release{name: "cli", tag: "c1"})
	h.publish(release{name: "cli", tag: "c2"})
	marker := filepath.Join(h.work, "old", "cli.uninstalling")
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	pathOpWhen(t, &removeFile, func(path string) error {
		if path == marker {
			return errInjected
		}
		return nil
	})
	before, beforeWork := snapshot(t, h.plugins), snapshot(t, h.work)
	_, err := h.install("cli", "c2")
	if err == nil || !strings.Contains(err.Error(), marker) || !strings.Contains(err.Error(), "nothing is changed") {
		t.Fatal(err)
	}
	sameSnapshot(t, before, snapshot(t, h.plugins))
	sameSnapshot(t, beforeWork, snapshot(t, h.work))
}

// failLstatWhen は、テストの間のみ、when が真である場合の at の lstat を失敗させる。
func failLstatWhen(t *testing.T, at string, when func() bool) {
	t.Helper()
	original := lstat
	swap(t, &lstat, func(path string) (fs.FileInfo, error) {
		if path == at && when() {
			return nil, &fs.PathError{Op: "lstat", Path: path, Err: errInjected}
		}
		return original(path)
	})
}

// old/<name>/ を確認できなければ、存在しないとみなさずに、install も uninstall も何も変更せずに失敗とする（唯一の
// 版である可能性のある old/<name>/ を見落とさないため）。
func TestUncheckableOldChangesNothing(t *testing.T) {
	h := newHarness(t)
	h.mustInstall(release{name: "cli", tag: "c1"})
	h.publish(release{name: "cli", tag: "c2"})
	failLstat(t, filepath.Join(h.work, "old", "cli"))
	before := snapshot(t, h.plugins)
	if _, err := h.install("cli", "c2"); !errors.Is(err, errInjected) || !strings.Contains(err.Error(), "cannot check") ||
		!strings.Contains(err.Error(), "nothing is changed") {
		t.Errorf("install: %v", err)
	}
	if _, err := Uninstall(h.options(), "cli"); !errors.Is(err, errInjected) ||
		!strings.Contains(err.Error(), "nothing is removed") {
		t.Errorf("uninstall: %v", err)
	}
	sameSnapshot(t, before, snapshot(t, h.plugins))
	if h.installedVersion("cli") != "c1" {
		t.Error("the installed version changed")
	}
}

// <Plug-Ins>/<name>/ が存在すれば、old/<name>/ を確認できなくても、記録と実行中の CLI の検証の誤り（その案内）を
// 先に返し、何も変更しない。
func TestUncheckableOldDoesNotHideTheEarlierErrors(t *testing.T) {
	for _, c := range []string{"runs inside", "no module"} {
		t.Run(c, func(t *testing.T) {
			h := newHarness(t)
			h.mustInstall(release{name: "cli", tag: "c1"})
			o := h.options()
			if c == "runs inside" {
				o.Executable = h.fakeExecutable()
			} else {
				module := filepath.Join(h.plugins, "cli", "cli.vwlibrary")
				if err := os.RemoveAll(module); err != nil {
					t.Fatal(err)
				}
			}
			failLstat(t, filepath.Join(h.work, "old", "cli"))
			before, beforeWork := snapshot(t, h.plugins), snapshot(t, h.work)
			_, err := Uninstall(o, "cli")
			var inside *RunsInsideError
			switch {
			case c == "runs inside" && !errors.As(err, &inside):
				t.Fatal(err)
			case c == "no module" && (err == nil || !strings.Contains(err.Error(), "run install to repair it first")):
				t.Fatal(err)
			}
			sameSnapshot(t, before, snapshot(t, h.plugins))
			sameSnapshot(t, beforeWork, snapshot(t, h.work))
		})
	}
}

// <Plug-Ins>/<name>/ が存在しない場合も、old/<name>/ を確認できなければ、インストールされていないとはみなさずに
// 失敗とする（old/<name>/ が唯一の版である可能性があるため）。
func TestUncheckableOldWithoutThePlugin(t *testing.T) {
	h := newHarness(t)
	h.mustInstall(release{name: "cli", tag: "c1"})
	failLstat(t, filepath.Join(h.work, "old", "demo"))
	beforeWork := snapshot(t, h.work)
	if _, err := Uninstall(h.options(), "demo"); !errors.Is(err, errInjected) ||
		!strings.Contains(err.Error(), "nothing is removed") {
		t.Fatal(err)
	}
	sameSnapshot(t, beforeWork, snapshot(t, h.work))
}

// old/<name>/ のみが残存し（<Plug-Ins>/<name>/ が存在しない）、標識を確認できなければ、中断した uninstall の続きか
// 否かを判定せずに、install も uninstall も何も変更せずに失敗とする。
func TestUncheckableMarkerChangesNothing(t *testing.T) {
	h := newHarness(t)
	h.mustInstall(release{name: "cli", tag: "c1"})
	h.publish(release{name: "cli", tag: "c2"})
	old := filepath.Join(h.work, "old", "cli")
	if err := os.MkdirAll(filepath.Dir(old), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(h.plugins, "cli"), old); err != nil {
		t.Fatal(err)
	}
	failLstat(t, filepath.Join(h.work, "old", "cli.uninstalling"))
	before, beforeWork := snapshot(t, h.plugins), snapshot(t, h.work)
	if _, err := h.install("cli", "c2"); !errors.Is(err, errInjected) || !strings.Contains(err.Error(), "cannot check") {
		t.Errorf("install: %v", err)
	}
	if _, err := Uninstall(h.options(), "cli"); !errors.Is(err, errInjected) ||
		!strings.Contains(err.Error(), "nothing is removed") {
		t.Errorf("uninstall: %v", err)
	}
	sameSnapshot(t, before, snapshot(t, h.plugins))
	sameSnapshot(t, beforeWork, snapshot(t, h.work))
}

// old/<name>/ が存在しなければ、標識は判定に使用しないため、確認できなくても install も uninstall も続行する。
func TestUncheckableMarkerWithoutOld(t *testing.T) {
	h := newHarness(t)
	h.mustInstall(release{name: "cli", tag: "c1"})
	h.publish(release{name: "cli", tag: "c2"})
	o, stderr := h.capturing()
	failLstat(t, filepath.Join(h.work, "old", "cli.uninstalling"))
	if result, err := Install(o, "cli", "c2", false); err != nil || result.Outcome != outcomeInstalled {
		t.Fatalf("install: %+v %v", result, err)
	}
	if strings.Contains(stderr.String(), "cannot check") {
		t.Errorf("install warned: %q", stderr.String())
	}
	if result, err := Uninstall(h.options(), "cli"); err != nil || result.Outcome != outcomeUninstalled {
		t.Fatalf("uninstall: %+v %v", result, err)
	}
}

// 差し替えの直前に <Plug-Ins>/<name>/ を確認できなければ、退避した CLI と構築したものを戻し、何も変更せずに失敗とする。
func TestUncheckableDestBeforeTheSwap(t *testing.T) {
	h := newHarness(t)
	h.mustInstall(release{name: "cli", tag: "c1"})
	zip := h.publish(release{name: "cli", tag: "c2"})
	// 擬似サーバーが zip を配信するゴルーチンで書き込むため、atomic とする。
	var fetched atomic.Bool
	h.onGet(zip, func() { fetched.Store(true) })
	failLstatWhen(t, filepath.Join(h.plugins, "cli"), fetched.Load)
	before := snapshot(t, h.plugins)
	if _, err := h.install("cli", "c2"); !errors.Is(err, errInjected) || !strings.Contains(err.Error(), "cannot check") {
		t.Fatal(err)
	}
	if !fetched.Load() {
		t.Fatal("failed before the swap was reached")
	}
	sameSnapshot(t, before, snapshot(t, h.plugins))
	if exists(filepath.Join(h.work, "staging", "cli")) || exists(filepath.Join(h.work, "staging", "cli.zip")) {
		t.Error("left the staging")
	}
}

// 前回の残存物の old/<name>/ を整理する前に <Plug-Ins>/<name>/ を確認できなければ、唯一の版か否かを判定せずに、
// 何も変更せずに失敗とする。
func TestUncheckableDestBeforeSettlingOld(t *testing.T) {
	h := newHarness(t)
	h.mustInstall(release{name: "cli", tag: "c1"})
	h.publish(release{name: "cli", tag: "c2"})
	old := filepath.Join(h.work, "old", "cli")
	if err := os.MkdirAll(old, 0o700); err != nil {
		t.Fatal(err)
	}
	// 整理は old を先に確認するため、その後の <Plug-Ins>/<name>/ のみを失敗させる（開始時の確認は通過させる）。
	var sawOld atomic.Bool
	original := lstat
	swap(t, &lstat, func(path string) (fs.FileInfo, error) {
		if path == old {
			sawOld.Store(true)
		}
		return original(path)
	})
	failLstatWhen(t, filepath.Join(h.plugins, "cli"), sawOld.Load)
	before, beforeWork := snapshot(t, h.plugins), snapshot(t, h.work)
	if _, err := h.install("cli", "c2"); !errors.Is(err, errInjected) || !strings.Contains(err.Error(), "cannot check") {
		t.Fatal(err)
	}
	sameSnapshot(t, before, snapshot(t, h.plugins))
	sameSnapshot(t, beforeWork, snapshot(t, h.work))
}

// 差し替えの後の整理で old/<name>/ を確認できなければ、新しい版がインストールされていることを示し、前の版が
// 残存しているものとして扱う。
func TestUncheckableOldAfterTheSwap(t *testing.T) {
	h := newHarness(t)
	h.mustInstall(release{name: "cli", tag: "c1"})
	h.publish(release{name: "cli", tag: "c2"})
	failLstatWhen(t, filepath.Join(h.work, "old", "cli"), func() bool { return h.installedVersion("cli") == "c2" })
	o, stderr := h.capturing()
	o.Executable = h.fakeExecutable()
	result, err := Install(o, "cli", "c2", false)
	message := fmt.Sprint(err) + " " + stderr.String()
	if !strings.Contains(message, "cannot check") || !strings.Contains(message, "the new version is installed") {
		t.Fatalf("%+v %v %q", result, err, stderr.String())
	}
	// 前の版が残存しているものとして扱い、退避した CLI を削除せずに前の版へ戻す。
	if _, err := os.Stat(filepath.Join(h.work, "old", "cli", "bin", edition.Command)); err != nil {
		t.Errorf("the CLI of the previous version is not put back: %v", err)
	}
}

// 同一のタグ（差し替えない。フックのみを実行する）ならば、前回の標識を削除できなくても通知して続行する。
func TestUpToDateInstallGoesOnWhenAStaleMarkerCannotBeDeleted(t *testing.T) {
	h := newHarness(t)
	h.mustInstall(release{name: "cli", tag: "c1"})
	marker := filepath.Join(h.work, "old", "cli.uninstalling")
	if err := os.MkdirAll(filepath.Dir(marker), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	pathOpWhen(t, &removeFile, func(path string) error {
		if path == marker {
			return errInjected
		}
		return nil
	})
	o, stderr := h.capturing()
	result, err := Install(o, "cli", "c1", false)
	if err != nil || result.Outcome != outcomeUpToDate {
		t.Fatalf("%+v %v", result, err)
	}
	if !strings.Contains(stderr.String(), marker) {
		t.Errorf("stderr: %q", stderr.String())
	}
}

// install --check は作業領域を変更しないため、作業領域がリンクであっても応答する。
func TestInstallCheckIgnoresTheWorkFolders(t *testing.T) {
	h := newHarness(t)
	h.mustInstall(release{name: "cli", tag: "c1"})
	h.publish(release{name: "cli", tag: "c2"})
	staging := filepath.Join(h.work, "staging")
	if err := os.RemoveAll(staging); err != nil {
		t.Fatal(err)
	}
	makeLink(t, "symlink", t.TempDir(), staging)
	if result, err := Install(h.options(), "cli", "c2", true); err != nil || result.Outcome != outcomeAvailable {
		t.Fatalf("%+v %v", result, err)
	}
}

// <Work> の下を確認できなければ（権限・到達できない共有）、install も uninstall も何も変更せずに失敗とする。
func TestUncheckableWorkFolder(t *testing.T) {
	h := newHarness(t)
	h.mustInstall(release{name: "cli", tag: "c1"})
	h.publish(release{name: "cli", tag: "c2"})
	failLstat(t, filepath.Join(h.work, "staging"))
	before := snapshot(t, h.plugins)
	if _, err := h.install("cli", "c2"); !errors.Is(err, errInjected) ||
		!strings.Contains(err.Error(), "cannot check the work folder") {
		t.Errorf("install: %v", err)
	}
	if _, err := Uninstall(h.options(), "cli"); !errors.Is(err, errInjected) ||
		!strings.Contains(err.Error(), "cannot check the work folder") {
		t.Errorf("uninstall: %v", err)
	}
	sameSnapshot(t, before, snapshot(t, h.plugins))
}

// <Work>・<Work>/staging・<Work>/old がリンク（Windows ではジャンクションも）であれば、install も uninstall も、
// リンク先に触れずに何も変更しない（名前をそのまま用いて構築した staging/<name>/ や old/<name>/ が、リンクを経由して
// 別のフォルダを指さないように）。
func TestWorkFoldersMustBePlain(t *testing.T) {
	kinds := []string{"symlink"}
	if runtime.GOOS == "windows" {
		kinds = append(kinds, "junction")
	}
	for _, kind := range kinds {
		for _, sub := range []string{".", "staging", "old"} {
			t.Run(kind+"/"+sub, func(t *testing.T) {
				h := newHarness(t)
				h.mustInstall(release{name: "cli", tag: "c1"})
				h.publish(release{name: "cli", tag: "c2"})
				// リンク先には、staging/<name>/ や old/<name>/ として参照されるフォルダを配置する。
				target := filepath.Join(h.tmp, "elsewhere")
				for _, dir := range []string{"cli", "staging/cli", "old/cli"} {
					mine := filepath.Join(target, filepath.FromSlash(dir))
					if err := os.MkdirAll(mine, 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(mine, "mine.txt"), []byte("mine"), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				link := filepath.Join(h.work, sub)
				if err := os.RemoveAll(link); err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
					t.Fatal(err)
				}
				makeLink(t, kind, target, link)
				before, beforeTarget := snapshot(t, h.plugins), snapshot(t, target)
				if _, err := h.install("cli", "c2"); err == nil || !strings.Contains(err.Error(), "not a plain folder") {
					t.Errorf("install: %v", err)
				}
				if _, err := Uninstall(h.options(), "cli"); err == nil || !strings.Contains(err.Error(), "not a plain folder") {
					t.Errorf("uninstall: %v", err)
				}
				sameSnapshot(t, before, snapshot(t, h.plugins))
				sameSnapshot(t, beforeTarget, snapshot(t, target))
			})
		}
	}
}

// <Work>/old がファイルである場合も、何も変更せずに失敗とする。
func TestOldFolderIsAFile(t *testing.T) {
	h := newHarness(t)
	h.mustInstall(release{name: "cli", tag: "c1"})
	h.publish(release{name: "cli", tag: "c2"})
	old := filepath.Join(h.work, "old")
	if err := os.RemoveAll(old); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, h.plugins)
	if _, err := h.install("cli", "c2"); err == nil || !strings.Contains(err.Error(), "not a plain folder") {
		t.Errorf("install: %v", err)
	}
	if _, err := Uninstall(h.options(), "cli"); err == nil || !strings.Contains(err.Error(), "not a plain folder") {
		t.Errorf("uninstall: %v", err)
	}
	sameSnapshot(t, before, snapshot(t, h.plugins))
	if data, err := os.ReadFile(old); err != nil || string(data) != "mine" {
		t.Error("the file changed", err)
	}
}

// makeLink は link に target を指すリンクを作成する（作成できなければテストを省略する。Windows のシンボリックリンクは
// 権限を要する）。
func makeLink(t *testing.T, kind, target, link string) {
	t.Helper()
	if kind == "junction" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
			t.Skip("cannot make a junction:", string(out), err)
		}
		return
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skip("cannot make a symbolic link:", err)
	}
}
