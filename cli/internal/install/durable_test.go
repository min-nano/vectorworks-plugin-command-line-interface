package install

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// syncLog は、テストの間に Sync したファイルとディレクトリ（差し替えた syncFile・syncDir が書く）。
type syncLog struct {
	mu    sync.Mutex
	files map[string]bool
	dirs  map[string]bool
	// full は、装置のキャッシュごと書き出す syncFile を呼んだファイルを呼んだ順に、entries は syncEntry を
	// 呼んだファイルを呼んだ順に並べる。
	full    []string
	entries []string
}

func (l *syncLog) file(path string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.files[path]
}

func (l *syncLog) dir(path string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.dirs[path]
}

// recordSyncs は、テストの間だけ syncFile・syncDir を、記録してから元の操作をするものに替える。fail が誤りを返せば、
// それで失敗させる。
func recordSyncs(t *testing.T, fail func(path string) error) *syncLog {
	t.Helper()
	log := &syncLog{files: map[string]bool{}, dirs: map[string]bool{}}
	if fail == nil {
		fail = func(string) error { return nil }
	}
	originalFile, originalEntry, originalDir := syncFile, syncEntry, syncDir
	logFile := func(original func(*os.File) error, order *[]string) func(*os.File) error {
		return func(file *os.File) error {
			if err := fail(file.Name()); err != nil {
				return err
			}
			log.mu.Lock()
			log.files[file.Name()] = true
			*order = append(*order, file.Name())
			log.mu.Unlock()
			return original(file)
		}
	}
	swap(t, &syncFile, logFile(originalFile, &log.full))
	swap(t, &syncEntry, logFile(originalEntry, &log.entries))
	swap(t, &syncDir, func(dir string) error {
		if err := fail(dir); err != nil {
			return err
		}
		log.mu.Lock()
		log.dirs[dir] = true
		log.mu.Unlock()
		return originalDir(dir)
	})
	return log
}

// 記録は、隣に書いたファイルを Sync してから名前を変え、置き換えた後に親のディレクトリを Sync する。
func TestReplaceFileSyncsBeforeRename(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, RecordFile)
	log := recordSyncs(t, nil)
	renamed := false
	renameWhen(t, func(from, to string) error {
		if to == path {
			renamed = true
			if !log.file(from) {
				t.Errorf("renamed %s before syncing it", from)
			}
			if log.dir(dir) {
				t.Error("synced the folder before the rename")
			}
		}
		return nil
	})
	if err := replaceFile(path, []byte("new")); err != nil {
		t.Fatal(err)
	}
	if !renamed || !log.dir(dir) {
		t.Fatalf("renamed %v, synced the folder %v", renamed, log.dir(dir))
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "new" {
		t.Fatal(string(data), err)
	}
}

// 置き換えた後に親のディレクトリを Sync できなくても、置き換えは済んでいるので成功にする（ディレクトリの Sync を
// 断るファイルシステムで、置き換えたのに失敗と答えない）。
func TestReplaceFileIgnoresTheFolderSync(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, RecordFile)
	recordSyncs(t, func(at string) error {
		if at == dir {
			return errInjected
		}
		return nil
	})
	if err := replaceFile(path, []byte("new")); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "new" {
		t.Fatal(string(data), err)
	}
}

// 展開したファイルとディレクトリは、全て Sync してから <Plug-Ins> へ置換する。
func TestInstallSyncsTheStagingBeforeTheSwap(t *testing.T) {
	h := newHarness(t)
	h.publish(release{name: "cli", tag: "c1"})
	log := recordSyncs(t, nil)
	stage := filepath.Join(h.work, "staging", "cli")
	dest := filepath.Join(h.plugins, "cli")
	checked := false
	renameWhen(t, func(from, to string) error {
		if from != stage || to != dest {
			return nil
		}
		checked = true
		err := filepath.WalkDir(stage, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				if !log.dir(path) {
					t.Errorf("the folder %s is not synced", path)
				}
			} else if entry.Name() != RecordFile && !log.file(path) {
				// 記録は隣に書いて Sync してから名前を変える（TestReplaceFileSyncsBeforeRename）。
				t.Errorf("the file %s is not synced", path)
			}
			return nil
		})
		if err != nil {
			t.Error(err)
		}
		return nil
	})
	if _, err := h.install("cli", "c1"); err != nil {
		t.Fatal(err)
	}
	if !checked {
		t.Fatal("the swap was not reached")
	}
	// 展開したファイルを syncEntry した後に、記録を syncFile（mac は F_FULLFSYNC）する（装置のキャッシュからの
	// 書き出しを、記録の Sync が一括して行う。durable.go）。
	if len(log.entries) == 0 || len(log.full) == 0 ||
		!strings.HasPrefix(filepath.Base(log.full[len(log.full)-1]), RecordFile+".new-") {
		t.Fatalf("entries %v, full %v", log.entries, log.full)
	}
	if !log.dir(h.plugins) {
		t.Error("the folder of plug-ins is not synced after the swap")
	}
}

// 展開したファイルや構築の場所を Sync できなければ、置換せずに失敗にする。
func TestInstallCannotSyncTheStaging(t *testing.T) {
	// 展開したファイルと、展開したディレクトリ（記録を置き換えた後の syncDir ではなく、syncTree が Sync するもの）。
	for _, at := range []string{"version.txt", "bin"} {
		t.Run(at, func(t *testing.T) {
			h := newHarness(t)
			h.mustInstall(release{name: "cli", tag: "c1"})
			h.publish(release{name: "cli", tag: "c2"})
			target := filepath.Join(h.work, "staging", "cli", at)
			recordSyncs(t, func(path string) error {
				if filepath.Clean(path) == filepath.Clean(target) {
					return errInjected
				}
				return nil
			})
			before := snapshot(t, h.plugins)
			if _, err := h.install("cli", "c2"); !errors.Is(err, errInjected) {
				t.Fatal(err)
			}
			sameSnapshot(t, before, snapshot(t, h.plugins))
		})
	}
}

// uninstall は、標識を書き込んで <Work>/old を Sync してから、プラグインのフォルダを移動する。
func TestUninstallSyncsTheMarkerBeforeMoving(t *testing.T) {
	h := newHarness(t)
	h.mustInstall(release{name: "cli", tag: "c1"})
	log := recordSyncs(t, nil)
	marker := filepath.Join(h.work, "old", "cli.uninstalling")
	moved := false
	renameWhen(t, func(from, to string) error {
		if from == filepath.Join(h.plugins, "cli") {
			moved = true
			if !log.file(marker) || !log.dir(filepath.Join(h.work, "old")) {
				t.Error("moved the folder before the marker was synced")
			}
		}
		return nil
	})
	if _, err := Uninstall(h.options(), "cli"); err != nil {
		t.Fatal(err)
	}
	if !moved {
		t.Fatal("the folder was not moved")
	}
}

// 標識を書き込んだ後で <Work>/old を Sync できなければ、標識を削除して、何も変更せずに失敗とする。
func TestUninstallCannotSyncTheMarker(t *testing.T) {
	h := newHarness(t)
	h.mustInstall(release{name: "cli", tag: "c1"})
	old := filepath.Join(h.work, "old")
	recordSyncs(t, func(path string) error {
		if path == old {
			return errInjected
		}
		return nil
	})
	before := snapshot(t, h.plugins)
	if _, err := Uninstall(h.options(), "cli"); !errors.Is(err, errInjected) {
		t.Fatal(err)
	}
	sameSnapshot(t, before, snapshot(t, h.plugins))
	if exists(filepath.Join(old, "cli.uninstalling")) {
		t.Error("left the marker")
	}
}

// writeSynced は、書けない・Sync できないときに誤りを返す。syncDirectory は、開けないディレクトリで誤りを返す
// （Windows では何もしない）。
func TestSyncHelpersReportErrors(t *testing.T) {
	dir := t.TempDir()
	if err := writeSynced(filepath.Join(dir, "missing", "file"), nil, 0o600); err == nil {
		t.Error("writeSynced into a missing folder should fail")
	}
	recordSyncs(t, func(string) error { return errInjected })
	if err := writeSynced(filepath.Join(dir, "file"), []byte("x"), 0o600); !errors.Is(err, errInjected) {
		t.Errorf("writeSynced: %v", err)
	}
	err := syncDirectory(filepath.Join(dir, "missing"))
	if runtime.GOOS == "windows" {
		if err != nil {
			t.Errorf("syncDirectory on Windows: %v", err)
		}
	} else if err == nil || !strings.Contains(err.Error(), "missing") {
		t.Errorf("syncDirectory: %v", err)
	}
	if err := syncTree(filepath.Join(dir, "missing")); err == nil {
		t.Error("syncTree of a missing folder should fail")
	}
}

// mkdirAllSynced は、作成した段の親のディレクトリを全て Sync する（作成した直後のフォルダへ移動したものが、電源断の
// 後にフォルダごと失われないように）。既に存在すれば Sync しない。作成・Sync できなければ、その誤りを返す。
func TestMkdirAllSyncedSyncsTheParentsOfWhatItMakes(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "a", "b", "c")
	log := recordSyncs(t, nil)
	if err := mkdirAllSynced(target, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, parent := range []string{dir, filepath.Join(dir, "a"), filepath.Join(dir, "a", "b")} {
		if !log.dir(parent) {
			t.Errorf("%s is not synced", parent)
		}
	}
	if log.dir(filepath.Dir(dir)) {
		t.Error("synced the parent of a folder that was already there")
	}
	again := recordSyncs(t, nil)
	if err := mkdirAllSynced(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if len(again.dirs) != 0 {
		t.Errorf("synced %v for a folder that was already there", again.dirs)
	}
	recordSyncs(t, func(string) error { return errInjected })
	if err := mkdirAllSynced(filepath.Join(dir, "d"), 0o700); !errors.Is(err, errInjected) {
		t.Errorf("sync: %v", err)
	}
	failMkdirAll(t, filepath.Join(dir, "e"))
	if err := mkdirAllSynced(filepath.Join(dir, "e"), 0o700); !errors.Is(err, errInjected) {
		t.Errorf("mkdir: %v", err)
	}
}

// uninstall が <Work>/old を作るときは、その項目（<Work> の中）も Sync してから、プラグインのフォルダを移す。
// 移した後にも、移したことを Sync してからフックを走らせる。
func TestUninstallSyncsANewOldFolder(t *testing.T) {
	h := newHarness(t)
	h.mustInstall(release{name: "cli", tag: "c1"})
	if err := os.RemoveAll(filepath.Join(h.work, "old")); err != nil {
		t.Fatal(err)
	}
	log := recordSyncs(t, nil)
	moved := false
	renameWhen(t, func(from, to string) error {
		if from == filepath.Join(h.plugins, "cli") {
			moved = true
			if !log.dir(h.work) {
				t.Error("moved the folder before the new old folder was synced in <Work>")
			}
		}
		return nil
	})
	if _, err := Uninstall(h.options(), "cli"); err != nil {
		t.Fatal(err)
	}
	if !moved || !log.dir(h.plugins) {
		t.Fatalf("moved %v, synced the folder of plug-ins %v", moved, log.dir(h.plugins))
	}
}

// install が前回の標識を削除した後に <Work>/old を Sync できなければ、他は何も変更せずに失敗とする。
func TestInstallSyncsAfterDeletingAStaleMarker(t *testing.T) {
	h := newHarness(t)
	h.mustInstall(release{name: "cli", tag: "c1"})
	h.publish(release{name: "cli", tag: "c2"})
	old := filepath.Join(h.work, "old")
	marker := filepath.Join(old, "cli.uninstalling")
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	recordSyncs(t, func(path string) error {
		if path == old {
			return errInjected
		}
		return nil
	})
	before := snapshot(t, h.plugins)
	if _, err := h.install("cli", "c2"); !errors.Is(err, errInjected) || !strings.Contains(err.Error(), "is deleted") {
		t.Fatal(err)
	}
	sameSnapshot(t, before, snapshot(t, h.plugins))
}

// install が前回の標識を削除したら、<Work>/old を Sync してから差し替える。
func TestInstallSyncsBeforeSwappingAfterDeletingAStaleMarker(t *testing.T) {
	h := newHarness(t)
	h.mustInstall(release{name: "cli", tag: "c1"})
	h.publish(release{name: "cli", tag: "c2"})
	old := filepath.Join(h.work, "old")
	if err := os.WriteFile(filepath.Join(old, "cli.uninstalling"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	log := recordSyncs(t, nil)
	swapped := false
	renameWhen(t, func(from, to string) error {
		if from == filepath.Join(h.plugins, "cli") {
			swapped = true
			if !log.dir(old) {
				t.Error("swapped before <Work>/old was synced after deleting the marker")
			}
		}
		return nil
	})
	if _, err := h.install("cli", "c2"); err != nil || !swapped {
		t.Fatal(err, swapped)
	}
}

// 標識が無くても（前回が削除した後に Sync できずに止まった場合）、差し替えの前に <Work>/old を Sync する。
func TestInstallSyncsTheOldFolderWithoutAMarker(t *testing.T) {
	h := newHarness(t)
	h.mustInstall(release{name: "cli", tag: "c1"})
	h.publish(release{name: "cli", tag: "c2"})
	old := filepath.Join(h.work, "old")
	log := recordSyncs(t, nil)
	swapped := false
	renameWhen(t, func(from, to string) error {
		if from == filepath.Join(h.plugins, "cli") {
			swapped = true
			if !log.dir(old) {
				t.Error("swapped before <Work>/old was synced")
			}
		}
		return nil
	})
	if _, err := h.install("cli", "c2"); err != nil || !swapped {
		t.Fatal(err, swapped)
	}
}

// discard は、前の版を構築の場所へ移動した後、移動先・移動元を Sync してから削除する。Sync できなければ削除せずに
// 構築の場所に残し（次回が削除する）、失敗とはしない。
func TestDiscardSyncsBeforeDeleting(t *testing.T) {
	h := newHarness(t)
	h.mustInstall(release{name: "cli", tag: "c1"})
	h.mustInstall(release{name: "cli", tag: "c2"})
	stage := filepath.Join(h.work, "staging")
	recordSyncs(t, func(path string) error {
		if path == stage {
			return errInjected
		}
		return nil
	})
	o, stderr := h.capturing()
	if _, err := Uninstall(o, "cli"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stderr.String(), "cannot be deleted yet") || !exists(filepath.Join(stage, "cli")) {
		t.Fatalf("stderr %q", stderr.String())
	}
}

// 構築の場所に残ったもの（前の版を移動した後に Sync できなかったもの）は、Sync してから削除する。Sync できなければ
// 削除せずに、install は何も変更せずに失敗とする。
func TestRemoveStagingSyncsBeforeDeleting(t *testing.T) {
	h := newHarness(t)
	h.mustInstall(release{name: "cli", tag: "c1"})
	h.publish(release{name: "cli", tag: "c2"})
	leftover := filepath.Join(h.work, "staging", "cli")
	if err := os.MkdirAll(leftover, 0o700); err != nil {
		t.Fatal(err)
	}
	recordSyncs(t, func(path string) error {
		if path == filepath.Join(h.work, "staging") {
			return errInjected
		}
		return nil
	})
	before := snapshot(t, h.plugins)
	if _, err := h.install("cli", "c2"); !errors.Is(err, errInjected) {
		t.Fatal(err)
	}
	sameSnapshot(t, before, snapshot(t, h.plugins))
	if !exists(leftover) {
		t.Error("deleted the leftover before syncing")
	}
}
