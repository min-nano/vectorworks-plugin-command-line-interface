package install

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/registry"
)

// liveRelease は、殻（モジュール・version.txt・フック）と、動作中に差し替えられる部分（payload/ と
// catalog.txt）に分割された demo のリリース。shell は殻の ID、paths は live.paths（nil なら
// payload・catalog.txt の順）。
func (h *harness) liveRelease(tag, shell string, paths []string) release {
	h.t.Helper()
	if paths == nil {
		paths = []string{"payload", "catalog.txt"}
	}
	install := hookPlan{Stdout: `{"ran":"install","tag":"` + tag + `"}`, Record: h.runs("demo")}
	uninstall := hookPlan{Stdout: `{"ran":"uninstall"}`, Record: h.runs("demo")}
	return release{
		name: "demo",
		tag:  tag,
		entries: []entry{
			{name: "demo.vwlibrary/Contents/MacOS/demo", body: "module " + tag, mode: 0o755},
			{name: "version.txt", body: tag},
			{name: "hooks/install.hook", body: planJSON(h.t, install)},
			{name: "hooks/uninstall.hook", body: planJSON(h.t, uninstall)},
			{name: "payload/body.vwpayload", body: "payload " + tag},
			{name: "payload/only-" + tag + ".txt", body: tag},
			{name: "catalog.txt", body: "catalog " + tag},
		},
		live: &registry.Live{Shell: shell, Paths: paths},
	}
}

// liveOptions は --live の Options。
func (h *harness) liveOptions() Options {
	o := h.options()
	o.Live = true
	return o
}

// demoFile は <Plug-Ins>/demo/ の rel の内容（無ければ空）。
func (h *harness) demoFile(rel string) string {
	data, err := os.ReadFile(filepath.Join(h.plugins, "demo", filepath.FromSlash(rel)))
	if err != nil {
		return ""
	}
	return string(data)
}

// demoRecord は <Plug-Ins>/demo/ の記録。
func (h *harness) demoRecord() *Record {
	h.t.Helper()
	record, err := readRecord(filepath.Join(h.plugins, "demo"))
	if err != nil {
		h.t.Fatal(err)
	}
	return record
}

// 動作中に、live.paths のみを差し替え、殻・フック・他のファイルは変更せず、フックも実行しない。記録は
// 新しいタグと、新しい版の paths の順になる。
func TestLiveInstallWhileRunning(t *testing.T) {
	h := newHarness(t)
	h.installCLI()
	h.mustInstall(h.liveRelease("t1", "s1", nil))
	runs := len(h.hookRuns("demo"))
	h.holdLock()
	h.publish(h.liveRelease("t2", "s1", []string{"catalog.txt", "payload"}))
	result, err := Install(h.liveOptions(), "demo", "t2", false)
	if err != nil {
		t.Fatal(err)
	}
	if result.Outcome != outcomeInstalled || !result.Live || result.Hook != nil || result.Tag != "t2" {
		t.Fatalf("%+v", result)
	}
	for rel, want := range map[string]string{
		"payload/body.vwpayload": "payload t2",
		"payload/only-t2.txt":    "t2",
		"payload/only-t1.txt":    "",
		"catalog.txt":            "catalog t2",
		// 殻の側は変更しない。
		"version.txt":                        "t1",
		"demo.vwlibrary/Contents/MacOS/demo": "module t1",
	} {
		if got := h.demoFile(rel); got != want {
			t.Errorf("%s: %q, want %q", rel, got, want)
		}
	}
	if got := len(h.hookRuns("demo")); got != runs {
		t.Errorf("the hook ran (%d runs, before %d)", got, runs)
	}
	record := h.demoRecord()
	if record.Tag != "t2" || record.LivePending != "" || record.HookPending ||
		strings.Join(record.Live.Paths, " ") != "catalog.txt payload" || record.Live.Shell != "s1" {
		t.Errorf("%+v %+v", record, record.Live)
	}
	for _, leftover := range []string{filepath.Join(h.work, "old", "demo.live"), filepath.Join(h.work, "staging", "demo"),
		filepath.Join(h.work, "staging", "demo.zip"), filepath.Join(h.work, "old", "demo")} {
		if exists(leftover) {
			t.Errorf("%s is left", leftover)
		}
	}
	// 同じタグは、フックを実行せずに up_to_date とする。
	result, err = Install(h.liveOptions(), "demo", "t2", false)
	if err != nil || result.Outcome != outcomeUpToDate || result.Hook != nil || len(h.hookRuns("demo")) != runs {
		t.Fatalf("%+v %v", result, err)
	}
	// 外す順は、記録の paths（新しい版の順）の逆になる。
	var order []string
	renameWhen(t, func(from, to string) error {
		if strings.Contains(to, "demo.live") {
			order = append(order, filepath.Base(from))
		}
		return nil
	})
	h.publish(h.liveRelease("t3", "s1", nil))
	if _, err := Install(h.liveOptions(), "demo", "t3", false); err != nil {
		t.Fatal(err)
	}
	if strings.Join(order, " ") != "payload catalog.txt" {
		t.Errorf("moved out in %v", order)
	}
}

// 載せる順は新しい版の paths の順で、全てを外してから載せる（古い版と新しい版が同時に並ばない）。
func TestLiveInstallOrder(t *testing.T) {
	h := newHarness(t)
	h.installCLI()
	h.mustInstall(h.liveRelease("t1", "s1", nil))
	h.holdLock()
	h.publish(h.liveRelease("t2", "s1", []string{"catalog.txt", "payload"}))
	var steps []string
	renameWhen(t, func(from, to string) error {
		// 各段で、payload と catalog.txt の版が混在しないことを確かめる。
		if body, catalog := h.demoFile("payload/body.vwpayload"), h.demoFile("catalog.txt"); body != "" && catalog != "" &&
			strings.Fields(body)[1] != strings.Fields(catalog)[1] {
			t.Errorf("mixed: %q and %q", body, catalog)
		}
		switch {
		case strings.Contains(to, "demo.live"):
			steps = append(steps, "out "+filepath.Base(from))
		case strings.Contains(from, filepath.Join("staging", "demo")) && !strings.Contains(from, RecordFile):
			steps = append(steps, "in "+filepath.Base(from))
		}
		return nil
	})
	if _, err := Install(h.liveOptions(), "demo", "t2", false); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(steps, ", "); got != "out catalog.txt, out payload, in catalog.txt, in payload" {
		t.Errorf("steps: %s", got)
	}
}

// 動作中に差し替えられなければ、何も変更せずに理由を付けて vectorworks_running とする。
func TestLiveInstallRefused(t *testing.T) {
	for name, c := range map[string]struct {
		next    func(h *harness) release
		prepare func(h *harness)
		want    string
	}{
		"another shell": {
			next: func(h *harness) release { return h.liveRelease("t2", "s2", nil) },
			want: "shell differs",
		},
		"other paths": {
			next: func(h *harness) release { return h.liveRelease("t2", "s1", []string{"payload"}) },
			want: "live.paths differ",
		},
		"no live in the new version": {
			next: func(h *harness) release { r := h.liveRelease("t2", "s1", nil); r.live = nil; return r },
			want: "declares no live",
		},
		"a part is missing": {
			next:    func(h *harness) release { return h.liveRelease("t2", "s1", nil) },
			prepare: func(h *harness) { os.Remove(filepath.Join(h.plugins, "demo", "catalog.txt")) },
			want:    "is missing",
		},
		"a part changed its kind": {
			next: func(h *harness) release {
				r := h.liveRelease("t2", "s1", nil)
				for i := range r.entries {
					if r.entries[i].name == "catalog.txt" {
						r.entries[i].name = "catalog.txt/inside"
					}
				}
				return r
			},
			want: "same kind",
		},
		"the module is renamed": {
			next: func(h *harness) release {
				r := h.liveRelease("t2", "s1", nil)
				r.entries[0].name = "other.vwlibrary/Contents/MacOS/demo"
				return r
			},
			want: "module is renamed",
		},
		"an install stopped halfway": {
			next: func(h *harness) release { return h.liveRelease("t2", "s1", nil) },
			prepare: func(h *harness) {
				os.MkdirAll(filepath.Join(h.work, "old", "demo"), 0o700)
			},
			want: "stopped halfway",
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.installCLI()
			h.mustInstall(h.liveRelease("t1", "s1", nil))
			if c.prepare != nil {
				c.prepare(h)
			}
			before := snapshot(t, h.plugins)
			h.holdLock()
			h.publish(c.next(h))
			result, err := Install(h.liveOptions(), "demo", "t2", false)
			if !errors.Is(err, ErrRunning) || result == nil || result.Outcome != outcomeRunning ||
				!strings.Contains(result.Message, c.want) {
				t.Fatalf("%+v %v", result, err)
			}
			sameSnapshot(t, before, snapshot(t, h.plugins))
			if exists(filepath.Join(h.work, "staging", "demo")) || exists(filepath.Join(h.work, "old", "demo.live")) {
				t.Error("left something in the work folder")
			}
		})
	}
}

// インストールされていないもの・フックの通過していないものも、動作中には差し替えない。
func TestLiveInstallRefusedWithoutAnInstalledVersion(t *testing.T) {
	h := newHarness(t)
	h.installCLI()
	h.holdLock()
	h.publish(h.liveRelease("t1", "s1", nil))
	result, err := Install(h.liveOptions(), "demo", "t1", false)
	if !errors.Is(err, ErrRunning) || !strings.Contains(result.Message, "not installed") || exists(filepath.Join(h.plugins, "demo")) {
		t.Fatalf("%+v %v", result, err)
	}
}

// --live でも、Vectorworks が動作していなければ、フォルダ全体を差し替えてフックを実行する。
func TestLiveInstallWhileStopped(t *testing.T) {
	h := newHarness(t)
	h.installCLI()
	h.mustInstall(h.liveRelease("t1", "s1", nil))
	h.publish(h.liveRelease("t2", "s2", nil))
	result, err := Install(h.liveOptions(), "demo", "t2", false)
	if err != nil || result.Outcome != outcomeInstalled || result.Live || result.Hook == nil {
		t.Fatalf("%+v %v", result, err)
	}
	if h.demoFile("version.txt") != "t2" || h.demoRecord().Live.Shell != "s2" {
		t.Error("the whole folder is not replaced")
	}
}

// --check は、動作中に差し替えられる見込みを live で示す。
func TestLiveCheck(t *testing.T) {
	h := newHarness(t)
	h.installCLI()
	h.mustInstall(h.liveRelease("t1", "s1", nil))
	h.holdLock()
	for tag, want := range map[string]bool{"t2": true, "t3": false} {
		shell := "s1"
		if !want {
			shell = "s2"
		}
		h.publish(h.liveRelease(tag, shell, nil))
		result, err := Install(h.options(), "demo", tag, true)
		if err != nil || result.Outcome != outcomeAvailable || result.Live != want {
			t.Errorf("%s: %+v %v", tag, result, err)
		}
	}
	result, err := Install(h.options(), "demo", "t1", true)
	if err != nil || result.Outcome != outcomeUpToDate || result.Live {
		t.Errorf("t1: %+v %v", result, err)
	}
}

// 載せる途中で失敗したら、載せたものと外したものを逆の順に戻し、記録の live_pending も除去する。
func TestLiveInstallUndo(t *testing.T) {
	h := newHarness(t)
	h.installCLI()
	h.mustInstall(h.liveRelease("t1", "s1", nil))
	before := snapshot(t, h.plugins)
	h.holdLock()
	h.publish(h.liveRelease("t2", "s1", nil))
	renameWhen(t, func(from, to string) error {
		if strings.Contains(from, filepath.Join("staging", "demo", "catalog.txt")) {
			return errInjected
		}
		return nil
	})
	if _, err := Install(h.liveOptions(), "demo", "t2", false); !errors.Is(err, errInjected) ||
		!strings.Contains(err.Error(), "restored") {
		t.Fatal(err)
	}
	sameSnapshot(t, before, snapshot(t, h.plugins))
	if exists(filepath.Join(h.work, "old", "demo.live")) || exists(filepath.Join(h.work, "staging", "demo")) {
		t.Error("left something in the work folder")
	}
}

// 戻す途中でも失敗したら、live_pending を残し、Vectorworks を終了してフォルダ全体を差し替えるよう示す。
// その後の --live は、外した前の版の唯一の写しかもしれない残存物があるため差し替えず、通常の置換が
// 残存物も削除する。
func TestLiveInstallStuck(t *testing.T) {
	h := newHarness(t)
	h.installCLI()
	h.mustInstall(h.liveRelease("t1", "s1", nil))
	unlock := h.holdLock()
	h.publish(h.liveRelease("t2", "s1", nil))
	restore := renameWhen(t, func(from, to string) error {
		if strings.Contains(from, filepath.Join("staging", "demo", "catalog.txt")) ||
			strings.Contains(from, filepath.Join("demo.live", "payload")) {
			return errInjected
		}
		return nil
	})
	if _, err := Install(h.liveOptions(), "demo", "t2", false); err == nil || !strings.Contains(err.Error(), "partly replaced") {
		t.Fatal(err)
	}
	restore()
	if h.demoRecord().LivePending != "t2" {
		t.Fatal("live_pending is not left")
	}
	result, err := Install(h.liveOptions(), "demo", "t2", false)
	if !errors.Is(err, ErrRunning) || !strings.Contains(result.Message, "stopped halfway") {
		t.Fatalf("%+v %v", result, err)
	}
	// --check も、インストールを完了していないため available とする。
	if result, err := Install(h.options(), "demo", "t2", true); err != nil || result.Outcome != outcomeAvailable {
		t.Fatalf("%+v %v", result, err)
	}
	unlock()
	if result, err := Install(h.options(), "demo", "t2", false); err != nil || result.Outcome != outcomeInstalled {
		t.Fatalf("%+v %v", result, err)
	}
	if exists(filepath.Join(h.work, "old", "demo.live")) || h.demoRecord().LivePending != "" || h.demoFile("version.txt") != "t2" {
		t.Error("the whole folder is not replaced and cleaned up")
	}
}

// live_pending があり、外した前の版の残存物が無ければ（外した後で停止し、OS が残存物を削除した場合など）、
// 欠けたパスを許容して --live で続きを行う。
func TestLiveInstallGoesOnFromPending(t *testing.T) {
	h := newHarness(t)
	h.installCLI()
	h.mustInstall(h.liveRelease("t1", "s1", nil))
	dest := filepath.Join(h.plugins, "demo")
	if err := os.RemoveAll(filepath.Join(dest, "payload")); err != nil {
		t.Fatal(err)
	}
	if err := editRecord(dest, func(fields map[string]json.RawMessage) bool {
		fields["live_pending"] = rawJSON("t2")
		return true
	}); err != nil {
		t.Fatal(err)
	}
	h.holdLock()
	h.publish(h.liveRelease("t2", "s1", nil))
	if result, err := Install(h.liveOptions(), "demo", "t2", false); err != nil || !result.Live {
		t.Fatalf("%+v %v", result, err)
	}
	if h.demoFile("payload/body.vwpayload") != "payload t2" || h.demoRecord().LivePending != "" {
		t.Error("not finished")
	}
}

// 完了した差し替えの残存物（記録に live_pending が無い）は、--live が削除してから差し替える。uninstall も
// 削除する。
func TestLiveLeftoverIsDeleted(t *testing.T) {
	h := newHarness(t)
	h.installCLI()
	h.mustInstall(h.liveRelease("t1", "s1", nil))
	leftover := filepath.Join(h.work, "old", "demo.live", "payload")
	if err := os.MkdirAll(leftover, 0o700); err != nil {
		t.Fatal(err)
	}
	unlock := h.holdLock()
	h.publish(h.liveRelease("t2", "s1", nil))
	if _, err := Install(h.liveOptions(), "demo", "t2", false); err != nil {
		t.Fatal(err)
	}
	if exists(leftover) {
		t.Error("the leftover is not deleted")
	}
	unlock()
	if err := os.MkdirAll(leftover, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := Uninstall(h.options(), "demo"); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(h.work, "old", "demo.live")) {
		t.Error("uninstall did not delete the leftover")
	}
}

// live を宣言した版は、live.paths が zip に無い・モジュールを指す・モジュールを含むならば、
// 動作中か否かによらずインストールしない。
func TestLivePathsAreChecked(t *testing.T) {
	for name, edit := range map[string]func(r *release){
		"missing":       func(r *release) { r.live.Paths = []string{"payload", "absent.txt"} },
		"the module":    func(r *release) { r.live.Paths = []string{"payload", "demo.vwlibrary"} },
		"in the module": func(r *release) { r.live.Paths = []string{"payload", "demo.vwlibrary/Contents"} },
		"the record":    func(r *release) { r.live.Paths = []string{"payload", RecordFile} },
		"holds a module": func(r *release) {
			r.extra = []entry{{name: "payload/inner.VLB", body: "x"}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.installCLI()
			r := h.liveRelease("t1", "s1", nil)
			edit(&r)
			h.publish(r)
			if _, err := h.install("demo", "t1"); err == nil || !strings.Contains(err.Error(), "live.paths") {
				t.Fatal(err)
			}
			if exists(filepath.Join(h.plugins, "demo")) {
				t.Error("installed")
			}
		})
	}
}

// Windows では、殻（の代わりのテスト）が開いているファイルの名前を変更できず、何も変更せずに失敗する
// （外した他のパスも戻す）。
func TestLiveInstallFileOpenOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows only: a file that is open cannot be renamed there")
	}
	h := newHarness(t)
	h.installCLI()
	h.mustInstall(h.liveRelease("t1", "s1", []string{"catalog.txt", "payload"}))
	before := snapshot(t, h.plugins)
	h.holdLock()
	h.publish(h.liveRelease("t2", "s1", nil))
	file, err := os.Open(filepath.Join(h.plugins, "demo", "catalog.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := Install(h.liveOptions(), "demo", "t2", false); err == nil || !strings.Contains(err.Error(), "restored") {
		t.Fatal(err)
	}
	file.Close()
	sameSnapshot(t, before, snapshot(t, h.plugins))
}
