package install

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/edition"
	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/fakeplugin"
	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/registry"
	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/spool"
)

func TestInstallFirstTime(t *testing.T) {
	h := newHarness(t)
	result := h.mustInstall(release{name: "cli", tag: "c1"})
	if result.Outcome != outcomeInstalled || result.Tag != "c1" || result.Requested != "c1" ||
		result.Target != testTarget || result.Registry != "default" || result.PluginsDir != h.plugins ||
		string(result.Hook) != `{"ran":"install","tag":"c1"}` {
		t.Fatalf("%+v", result)
	}
	if h.installedVersion("cli") != "c1" {
		t.Fatal("not installed")
	}
	// 実行ビットを保持する。
	if info, err := os.Stat(filepath.Join(h.plugins, "cli", "bin", edition.Command)); err != nil || info.Mode().Perm()&0o100 == 0 && os.PathSeparator == '/' {
		t.Fatalf("%v %v", info, err)
	}
	record, err := readRecord(filepath.Join(h.plugins, "cli"))
	if err != nil {
		t.Fatal(err)
	}
	if record.Name != "cli" || record.Registry != "default" || record.Tag != "c1" || record.Target != testTarget ||
		record.Module != "cli.vwlibrary" || strings.Join(record.Hooks.Install, " ") != "sh hooks/install.hook" {
		t.Fatalf("%+v", record)
	}
	// 構築の場所は残存しない。
	if exists(filepath.Join(h.work, "staging", "cli")) || exists(filepath.Join(h.work, "staging", "cli.zip")) ||
		exists(filepath.Join(h.work, "old", "cli")) {
		t.Fatal("left the staging or old folder")
	}
}

// フックの実行方法: 作業ディレクトリはプラグインのフォルダであり、VW2026_HOOK_* を渡す。sh の後の
// 引数はそのまま渡す。
func TestInstallHookEnvironment(t *testing.T) {
	h := newHarness(t)
	h.mustInstall(release{name: "cli", tag: "c1"})
	hooks := registry.Hooks{Install: []string{"sh", "hooks/install.hook", "a b", "--x"}, Uninstall: []string{"sh", "hooks/uninstall.hook"}}
	t.Setenv(edition.EnvPrefix+"HOOK_TAG", "from the caller")
	// 他の版の名前も渡さない（cli のフックは渡された名前で版を決定し、両方存在すると拒否する）。
	other := "VW2025_HOOK_INSTALL_DIR"
	if edition.Year == "2025" {
		other = "VW2026_HOOK_INSTALL_DIR"
	}
	t.Setenv(other, "from the caller")
	t.Setenv("vw1999_hook_name", "from the caller")
	h.mustInstall(release{name: "cli", tag: "c2", hooks: &hooks})
	runs := h.hookRuns("cli")
	if len(runs) != 2 {
		t.Fatalf("%+v", runs)
	}
	dest := filepath.Join(h.plugins, "cli")
	first, second := runs[0], runs[1]
	if first.Env[edition.EnvPrefix+"HOOK_PREVIOUS_TAG"] != "" || first.Env[edition.EnvPrefix+"HOOK_TAG"] != "c1" {
		t.Errorf("first: %+v", first)
	}
	want := map[string]string{
		edition.EnvPrefix + "HOOK_NAME":         "cli",
		edition.EnvPrefix + "HOOK_TAG":          "c2",
		edition.EnvPrefix + "HOOK_PREVIOUS_TAG": "c1",
		edition.EnvPrefix + "HOOK_TARGET":       testTarget,
		edition.EnvPrefix + "HOOK_PLUGIN_DIR":   dest,
		edition.EnvPrefix + "HOOK_INSTALL_DIR":  dest,
	}
	for name, value := range want {
		if second.Env[name] != value {
			t.Errorf("%s = %q, want %q", name, second.Env[name], value)
		}
	}
	if len(second.Env) != len(want) {
		t.Errorf("the hook got other variables: %+v", second.Env)
	}
	if !SameDirectory(second.Dir, dest) || strings.Join(second.Args, "|") != "a b|--x" {
		t.Errorf("second: %+v", second)
	}
}

func TestInstallUpdatesAndCleansUp(t *testing.T) {
	h := newHarness(t)
	h.mustInstall(release{name: "cli", tag: "c1"})
	result := h.mustInstall(release{name: "cli", tag: "c2"})
	if result.Outcome != outcomeInstalled || h.installedVersion("cli") != "c2" {
		t.Fatalf("%+v", result)
	}
	for _, path := range []string{"staging/cli", "staging/cli.zip", "old/cli"} {
		if exists(filepath.Join(h.work, filepath.FromSlash(path))) {
			t.Errorf("left %s", path)
		}
	}
}

// 同じタグならば、zip もマニフェストも取得せず（タグで直接指す規則でターゲットも同じ）、
// 差し替えずに記録に複製したフックのみを実行する。
func TestInstallSameTagRunsOnlyTheRecordedHook(t *testing.T) {
	h := newHarness(t)
	zip := h.publish(release{name: "cli", tag: "c1"})
	if _, err := h.install("cli", "c1"); err != nil {
		t.Fatal(err)
	}
	// 提供側が同じ場所のマニフェストを差し替えても、インストールしていないフックは実行されない。
	other := hookPlan{Stdout: `{"ran":"replaced"}`}
	h.publish(release{name: "cli", tag: "c1", install: &other})
	before := snapshot(t, h.plugins)
	result, err := h.install("cli", "c1")
	if err != nil {
		t.Fatal(err)
	}
	if result.Outcome != outcomeUpToDate || string(result.Hook) != `{"ran":"install","tag":"c1"}` {
		t.Fatalf("%+v", result)
	}
	if h.hit("/cli/c1/"+edition.Command+".json") != 1 || h.hit(zip) != 1 {
		t.Fatalf("fetched again: manifest %d, zip %d", h.hit("/cli/c1/"+edition.Command+".json"), h.hit(zip))
	}
	sameSnapshot(t, before, snapshot(t, h.plugins))
	runs := h.hookRuns("cli")
	if len(runs) != 2 || runs[1].Env[edition.EnvPrefix+"HOOK_PREVIOUS_TAG"] != "c1" || runs[1].Env[edition.EnvPrefix+"HOOK_TAG"] != "c1" {
		t.Fatalf("%+v", runs)
	}
}

// latest のように定められた場所を指す規則では、現在のタグを知るためにマニフェストを取得するが、
// zip は取得しない。
func TestInstallLatestFetchesOnlyTheManifest(t *testing.T) {
	h := newHarness(t)
	zip := h.publish(release{name: "cli", tag: "c1", latest: true})
	result, err := h.install("cli", "latest")
	if err != nil || result.Outcome != outcomeInstalled || result.Tag != "c1" || result.Requested != "latest" {
		t.Fatalf("%+v %v", result, err)
	}
	result, err = h.install("cli", "latest")
	if err != nil || result.Outcome != outcomeUpToDate || result.Tag != "c1" {
		t.Fatalf("%+v %v", result, err)
	}
	if h.hit("/cli/latest/"+edition.Command+".json") != 2 || h.hit(zip) != 1 {
		t.Fatalf("manifest %d, zip %d", h.hit("/cli/latest/"+edition.Command+".json"), h.hit(zip))
	}
}

// 同じタグでもターゲットが異なれば、マニフェストを取得して再インストールする。
func TestInstallSameTagOtherTargetReinstalls(t *testing.T) {
	h := newHarness(t)
	h.mustInstall(release{name: "cli", tag: "c1"})
	path := filepath.Join(h.plugins, "cli", RecordFile)
	rewriteRecord(t, path, func(r *Record) { r.Target = "macos-x64" })
	result, err := h.install("cli", "c1")
	if err != nil || result.Outcome != outcomeInstalled {
		t.Fatalf("%+v %v", result, err)
	}
	if h.hit("/cli/c1/"+edition.Command+".json") != 2 {
		t.Fatal("the manifest was not fetched")
	}
}

// 記録の module が存在しなければ（ウイルス対策が隔離したなど）、同じタグでも再インストールする。
func TestInstallSameTagWithoutModuleReinstalls(t *testing.T) {
	h := newHarness(t)
	h.mustInstall(release{name: "cli", tag: "c1"})
	if err := os.RemoveAll(filepath.Join(h.plugins, "cli", "cli.vwlibrary")); err != nil {
		t.Fatal(err)
	}
	result, err := h.install("cli", "c1")
	if err != nil || result.Outcome != outcomeInstalled || !exists(filepath.Join(h.plugins, "cli", "cli.vwlibrary")) {
		t.Fatalf("%+v %v", result, err)
	}
}

func rewriteRecord(t *testing.T, path string, change func(*Record)) {
	t.Helper()
	record, err := readRecord(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	change(record)
	data, _ := json.Marshal(record)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestInstallCheck(t *testing.T) {
	h := newHarness(t)
	h.publish(release{name: "cli", tag: "c1", latest: true})
	check := func(tag string) *InstallResult {
		t.Helper()
		result, err := Install(h.options(), "cli", tag, true)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	if r := check("latest"); r.Outcome != outcomeAvailable || r.Tag != "c1" {
		t.Fatalf("nothing installed: %+v", r)
	}
	if exists(filepath.Join(h.plugins, "cli")) || exists(h.work) {
		t.Fatal("--check changed something")
	}
	h.mustInstall(release{name: "cli", tag: "c1", latest: true})
	// --check は Vectorworks が実行中でも応答する。
	h.holdLock()
	before := snapshot(t, h.plugins)
	if r := check("latest"); r.Outcome != outcomeUpToDate {
		t.Fatalf("%+v", r)
	}
	h.publish(release{name: "cli", tag: "c2", latest: true})
	if r := check("latest"); r.Outcome != outcomeAvailable || r.Tag != "c2" {
		t.Fatalf("%+v", r)
	}
	sameSnapshot(t, before, snapshot(t, h.plugins))
	if len(h.hookRuns("cli")) != 1 {
		t.Fatal("--check ran a hook")
	}
}

// Vectorworks が実行中であれば、同じタグでもフックを実行せず、何も変更しない。
func TestInstallWhileRunning(t *testing.T) {
	h := newHarness(t)
	h.mustInstall(release{name: "cli", tag: "c1"})
	h.publish(release{name: "cli", tag: "c2"})
	h.holdLock()
	before := snapshot(t, h.plugins)
	for _, tag := range []string{"c1", "c2"} {
		result, err := h.install("cli", tag)
		if !errors.Is(err, ErrRunning) || result == nil || result.Outcome != outcomeRunning {
			t.Fatalf("%s: %+v %v", tag, result, err)
		}
	}
	if h.hit("/cli/c2/cli-"+testTarget+".zip") != 0 {
		t.Fatal("fetched the zip while running")
	}
	sameSnapshot(t, before, snapshot(t, h.plugins))
	if len(h.hookRuns("cli")) != 1 {
		t.Fatal("ran a hook while running")
	}
}

// 手順 2 で確認した後、zip を取得する間に起動した Vectorworks も、差し替えの直前に検出して何も
// 変更しない。
func TestInstallLockTakenWhileDownloading(t *testing.T) {
	h := newHarness(t)
	h.mustInstall(release{name: "cli", tag: "c1"})
	zip := h.publish(release{name: "cli", tag: "c2"})
	h.onGet(zip, func() { h.holdLock() })
	before := snapshot(t, h.plugins)
	result, err := h.install("cli", "c2")
	if !errors.Is(err, ErrRunning) || result.Outcome != outcomeRunning {
		t.Fatalf("%+v %v", result, err)
	}
	sameSnapshot(t, before, snapshot(t, h.plugins))
	if exists(filepath.Join(h.work, "staging", "cli")) || exists(filepath.Join(h.work, "staging", "cli.zip")) {
		t.Fatal("left the staging folder")
	}
}

func TestInstallBadZipChangesNothing(t *testing.T) {
	module := entry{name: "demo.vwlibrary/x", body: "m"}
	for name, r := range map[string]release{
		"sha256":           {sha: strings.Repeat("0", 64)},
		"no module":        {entries: []entry{{name: "a.txt", body: "a"}}},
		"two modules":      {entries: []entry{module, {name: "other.vwlibrary/x", body: "m"}}},
		"windows module":   {entries: []entry{{name: "demo.vlb", body: "m"}}},
		"symbolic link":    {extra: []entry{{name: "link", body: "/etc/passwd", mode: os.ModeSymlink | 0o777}}},
		"dotdot":           {extra: []entry{{name: "../escape", body: "x"}}},
		"dotdot inside":    {extra: []entry{{name: "a/../../escape", body: "x"}}},
		"absolute":         {extra: []entry{{name: "/escape", body: "x"}}},
		"backslash":        {extra: []entry{{name: `hooks\x`, body: "x"}}},
		"duplicate":        {extra: []entry{{name: "version.txt", body: "again"}}},
		"no install hook":  {hooks: &registry.Hooks{Install: []string{"sh", "hooks/missing.hook"}}},
		"no uninstall":     {hooks: &registry.Hooks{Uninstall: []string{"powershell", "hooks/missing.ps1"}}},
		"hook is a folder": {hooks: &registry.Hooks{Install: []string{"sh", "hooks"}}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			h.installCLI()
			h.mustInstall(release{name: "demo", tag: "d1"})
			r.name, r.tag = "demo", "d2"
			if r.entries != nil {
				r.entries = append(r.entries, entry{name: "version.txt", body: "d2"})
			}
			h.publish(r)
			before := snapshot(t, h.plugins)
			if result, err := h.install("demo", "d2"); err == nil {
				t.Fatalf("%+v", result)
			}
			sameSnapshot(t, before, snapshot(t, h.plugins))
			if exists(filepath.Join(h.tmp, "escape")) || exists(filepath.Join(h.work, "escape")) {
				t.Fatal("wrote outside the folder")
			}
			if exists(filepath.Join(h.work, "staging", "demo")) || exists(filepath.Join(h.work, "staging", "demo.zip")) {
				t.Fatal("left the staging folder")
			}
		})
	}
}

// インストール先に、記録の無い・読み取れない・別の名前・別のレジストリのフォルダが存在すれば、何も
// 変更しない。
func TestInstallRefusesForeignFolders(t *testing.T) {
	for name, prepare := range map[string]func(t *testing.T, dir string){
		"no record": func(t *testing.T, dir string) { os.Remove(filepath.Join(dir, RecordFile)) },
		"broken":    func(t *testing.T, dir string) { os.WriteFile(filepath.Join(dir, RecordFile), []byte("{"), 0o644) },
		"version": func(t *testing.T, dir string) {
			os.WriteFile(filepath.Join(dir, RecordFile), []byte(`{"record_version":2,"name":"demo"}`), 0o644)
		},
		"name": func(t *testing.T, dir string) {
			rewriteRecord(t, filepath.Join(dir, RecordFile), func(r *Record) { r.Name = "other" })
		},
		"registry": func(t *testing.T, dir string) {
			rewriteRecord(t, filepath.Join(dir, RecordFile), func(r *Record) { r.Registry = "/elsewhere.json" })
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			h.installCLI()
			h.mustInstall(release{name: "demo", tag: "d1"})
			prepare(t, filepath.Join(h.plugins, "demo"))
			h.publish(release{name: "demo", tag: "d2"})
			before := snapshot(t, h.plugins)
			result, err := h.install("demo", "d2")
			if err == nil || !strings.Contains(err.Error(), filepath.Join(h.plugins, "demo")) {
				t.Fatalf("%+v %v", result, err)
			}
			sameSnapshot(t, before, snapshot(t, h.plugins))
		})
	}
}

// cli 以外は、cli がインストールされている <Plug-Ins> にのみインストールし、そこからのみ
// アンインストールする（Vectorworks が実行中であるか否かを <Plug-Ins>/cli/spool のロックで
// 判定するため）。cli の記録の module が存在しなければ、Vectorworks が実行中であっても、install と
// uninstall はいずれも cli の記録の誤りを応答し（同じ順序で検証する）、<Plug-Ins> も <Work> も
// 変更しない。
func TestOtherPluginNeedsCLI(t *testing.T) {
	h := newHarness(t)
	h.publish(release{name: "demo", tag: "d1"})
	if _, err := h.install("demo", "d1"); err == nil || !strings.Contains(err.Error(), "has no cli") {
		t.Fatal(err)
	}
	if exists(filepath.Join(h.plugins, "demo")) {
		t.Fatal("installed without cli")
	}
	for _, running := range []bool{false, true} {
		t.Run(fmt.Sprintf("running=%v", running), func(t *testing.T) {
			h := newHarness(t)
			h.installCLI()
			h.mustInstall(release{name: "demo", tag: "d1"})
			os.RemoveAll(filepath.Join(h.plugins, "cli", "cli.vwlibrary"))
			if running {
				defer h.holdLock()()
			}
			// 1 回ごとに、何も変更していないことを確認する（一方が残置したものを、他方が整理して
			// 隠さないように）。
			for _, c := range []struct {
				name string
				run  func() error
			}{
				{"install", func() error { _, err := h.install("demo", "d1"); return err }},
				{"uninstall", func() error { _, err := Uninstall(h.options(), "demo"); return err }},
			} {
				plugins, work := snapshot(t, h.plugins), snapshot(t, h.work)
				if err := c.run(); err == nil || !strings.Contains(err.Error(), "has no cli") {
					t.Errorf("%s: %v", c.name, err)
				}
				sameSnapshot(t, plugins, snapshot(t, h.plugins))
				sameSnapshot(t, work, snapshot(t, h.work))
			}
		})
	}
}

// cli の install・uninstall が途中で停止して <Plug-Ins>/cli/ が存在しない場合、cli 以外の
// install・uninstall は、Vectorworks を終了して cli の操作を完了するよう付記して拒否し、何も
// 変更しない。以前の版を読み込んだ Vectorworks が <Work>/old/cli/spool のロックを保持していても同様
// （checkCLI が先に応答する）。
func TestNoCLIAfterStoppedCLISwap(t *testing.T) {
	h := newHarness(t)
	h.installCLI()
	h.mustInstall(release{name: "demo", tag: "d1"})
	old := filepath.Join(h.work, "old")
	if err := os.MkdirAll(old, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(h.plugins, "cli"), filepath.Join(old, "cli")); err != nil {
		t.Fatal(err)
	}
	lock := filepath.Join(old, "cli", spool.SpoolDirName)
	if err := os.MkdirAll(lock, 0o700); err != nil {
		t.Fatal(err)
	}
	defer fakeplugin.HoldLock(t, lock)()
	plugins, work := snapshot(t, h.plugins), snapshot(t, h.work)
	noCLI := func(err error) bool {
		return err != nil && strings.Contains(err.Error(), "has no cli") &&
			strings.Contains(err.Error(), "quit Vectorworks") &&
			strings.Contains(err.Error(), "--plugins-dir "+h.plugins)
	}
	if _, err := h.install("demo", "d1"); !noCLI(err) {
		t.Fatalf("install: %v", err)
	}
	if _, err := Uninstall(h.options(), "demo"); !noCLI(err) {
		t.Fatalf("uninstall: %v", err)
	}
	sameSnapshot(t, plugins, snapshot(t, h.plugins))
	sameSnapshot(t, work, snapshot(t, h.work))
}

// 差し替えの 1 つ目（<Plug-Ins>/<name> を移動する）と 2 つ目（構築したものを配置する）の失敗で元に
// 戻る。
func TestInstallRenameFailureRestores(t *testing.T) {
	for name, from := range map[string]func(h *harness) string{
		"first":  func(h *harness) string { return filepath.Join(h.plugins, "cli") },
		"second": func(h *harness) string { return filepath.Join(h.work, "staging", "cli") },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.mustInstall(release{name: "cli", tag: "c1"})
			h.publish(release{name: "cli", tag: "c2"})
			executable := filepath.Join(h.plugins, "cli", "bin", edition.Command)
			failRename(t, from(h), "")
			before := snapshot(t, h.plugins)
			o := h.options()
			o.Executable = executable
			if _, err := Install(o, "cli", "c2", false); err == nil {
				t.Fatal("should fail")
			}
			sameSnapshot(t, before, snapshot(t, h.plugins))
			if len(oldCLIs(t, h)) != 0 {
				t.Fatal("the moved CLI was not put back")
			}
		})
	}
}

// oldCLIs は <Work>/old/ の直下の退避した CLI。
func oldCLIs(t *testing.T, h *harness) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(h.work, "old", edition.Command+"*.old-*"))
	if err != nil {
		t.Fatal(err)
	}
	return matches
}

// フックが失敗したら以前の版へ巻き戻す（初回のインストールでは何も残置しない）。標準出力が JSON の
// オブジェクト 1 つでない場合も失敗。
func TestInstallHookFailureRestores(t *testing.T) {
	for name, plan := range map[string]hookPlan{
		"exit":        {Exit: 3},
		"not JSON":    {Stdout: "done"},
		"two values":  {Stdout: `{"a":1}{"b":2}`},
		"array":       {Stdout: `[1]`},
		"broken":      {Stdout: `{"a":`},
		"invalid utf": {Raw: []byte("{\"a\":\"\xff\"}")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			plan := plan
			if result, err := h.install("cli", "c0"); err == nil {
				t.Fatalf("%+v", result)
			}
			h.publish(release{name: "cli", tag: "c0", install: &plan})
			if _, err := h.install("cli", "c0"); err == nil {
				t.Fatal("should fail")
			}
			if exists(filepath.Join(h.plugins, "cli")) {
				t.Fatal("left the first install")
			}
			h.mustInstall(release{name: "cli", tag: "c1"})
			h.publish(release{name: "cli", tag: "c2", install: &plan})
			executable := filepath.Join(h.plugins, "cli", "bin", edition.Command)
			before := snapshot(t, h.plugins)
			o := h.options()
			o.Executable = executable
			if _, err := Install(o, "cli", "c2", false); err == nil {
				t.Fatal("should fail")
			}
			sameSnapshot(t, before, snapshot(t, h.plugins))
			if exists(filepath.Join(h.work, "old", "cli")) || exists(filepath.Join(h.work, "staging", "cli")) {
				t.Fatal("left old or staging")
			}
		})
	}
}

// フックの出力: 空ならば {}、BOM と前後の空白は許容する。
func TestHookOutput(t *testing.T) {
	for in, want := range map[string]string{
		"":                             "{}",
		" \n":                          "{}",
		"\xef\xbb\xbf{\"a\": 1}":       `{"a":1}`,
		"\r\n{\n \"a\": [1, 2]\n}\r\n": `{"a":[1,2]}`,
	} {
		got, err := hookOutput([]byte(in))
		if err != nil || string(got) != want {
			t.Errorf("%q: %s %v", in, got, err)
		}
	}
}

// フックの実行中に起動した Vectorworks が新しい版を読み込んでロックを取得したら、巻き戻さずに新しい
// 版を残置する。
func TestInstallHookFailureWhileRunningKeepsTheNewVersion(t *testing.T) {
	h := newHarness(t)
	h.mustInstall(release{name: "cli", tag: "c1"})
	h.publish(release{name: "cli", tag: "c2", install: h.lockingHook(hookPlan{Exit: 1})})
	done, unlock := h.lockWhenHookStarts(h.cliSpool())
	_, err := h.install("cli", "c2")
	<-done
	if err == nil || !strings.Contains(err.Error(), "Vectorworks started") {
		t.Fatal(err)
	}
	old := filepath.Join(h.work, "old", "cli")
	if h.installedVersion("cli") != "c2" || !exists(old) {
		t.Fatal("the new version should stay, and the previous one in old")
	}
	unlock()
	// Vectorworks を終了しても、install を完了するまで uninstall は old を削除せずに拒否し、同じ
	// タグの install を示す。
	if _, err := Uninstall(h.options(), "cli"); err == nil || !strings.Contains(err.Error(), "install cli@c2") ||
		!strings.Contains(err.Error(), "registry default") || !strings.Contains(err.Error(), h.plugins) {
		t.Fatal(err)
	}
	// 同じタグで再実行すると、フックのみが実行され、退避した以前の版を整理する。
	os.WriteFile(filepath.Join(h.plugins, "cli", "hooks", "install.hook"), []byte(planJSON(t, hookPlan{Stdout: "{}"})), 0o644)
	if result, err := h.install("cli", "c2"); err != nil || result.Outcome != outcomeUpToDate {
		t.Fatalf("%+v %v", result, err)
	}
	if exists(old) {
		t.Fatal("left the previous version")
	}
	if result, err := Uninstall(h.options(), "cli"); err != nil || result.Outcome != outcomeUninstalled {
		t.Fatalf("%+v %v", result, err)
	}
}

// 同じタグでフックのみを実行した回で退避した以前の版を整理できなくても、up_to_date のまま通知する。
func TestInstallSameTagCannotSettleOld(t *testing.T) {
	h := newHarness(t)
	h.mustInstall(release{name: "cli", tag: "c1"})
	old := filepath.Join(h.work, "old", "cli")
	copyDir(t, filepath.Join(h.plugins, "cli"), old)
	failRename(t, old, "")
	o, stderr := h.capturing()
	if result, err := Install(o, "cli", "c1", false); err != nil || result.Outcome != outcomeUpToDate {
		t.Fatalf("%+v %v", result, err)
	}
	if !exists(old) || !strings.Contains(stderr.String(), old) {
		t.Fatalf("should leave old and say so: %s", stderr.String())
	}
}

// 差し替えに成功した install は、残存していた中断した uninstall の標識を削除する。
func TestInstallRemovesUninstallMarker(t *testing.T) {
	h := newHarness(t)
	marker := filepath.Join(h.work, "old", "cli.uninstalling")
	os.MkdirAll(filepath.Dir(marker), 0o700)
	os.WriteFile(marker, nil, 0o600)
	h.mustInstall(release{name: "cli", tag: "c1"})
	if exists(marker) {
		t.Fatal("left the marker")
	}
}

// 以前の回が残置した <Work>/old/<name>/: <Plug-Ins>/<name>/ が存在し記録が正しければ削除し、記録が
// 正しくなければ別の場所へ移動する。<Plug-Ins>/<name>/ が存在しなければ何も変更せずに拒否する。
func TestInstallLeftoverOld(t *testing.T) {
	h := newHarness(t)
	h.mustInstall(release{name: "cli", tag: "c1"})
	old := filepath.Join(h.work, "old", "cli")
	copyDir(t, filepath.Join(h.plugins, "cli"), old)
	h.mustInstall(release{name: "cli", tag: "c2"})
	if exists(old) {
		t.Fatal("left old")
	}

	copyDir(t, filepath.Join(h.plugins, "cli"), old)
	os.WriteFile(filepath.Join(old, RecordFile), []byte("{"), 0o644)
	h.mustInstall(release{name: "cli", tag: "c3"})
	kept, _ := filepath.Glob(filepath.Join(h.work, "old", "cli.kept-*"))
	if exists(old) || len(kept) != 1 || !exists(filepath.Join(kept[0], RecordFile)) {
		t.Fatalf("should move old aside: %v", kept)
	}

	// <Plug-Ins>/<name>/ が存在しなければ、old が唯一の版である可能性がある。
	if err := os.Rename(filepath.Join(h.plugins, "cli"), old); err != nil {
		t.Fatal(err)
	}
	h.publish(release{name: "cli", tag: "c4"})
	// 戻すことは案内しない（停止した回が実行中の CLI を退避していれば、old は CLI を欠いている）。
	if _, err := h.install("cli", "c4"); err == nil || !strings.Contains(err.Error(), "only copy") ||
		!strings.Contains(err.Error(), "do not move it back") {
		t.Fatal(err)
	}
	if !exists(filepath.Join(old, "version.txt")) || exists(filepath.Join(h.plugins, "cli")) {
		t.Fatal("changed something")
	}
	// 標識も存在すれば、停止した uninstall の続きを示す。
	os.WriteFile(filepath.Join(h.work, "old", "cli.uninstalling"), nil, 0o600)
	if _, err := h.install("cli", "c4"); err == nil || !strings.Contains(err.Error(), "run uninstall cli again") {
		t.Fatal(err)
	}
	if !exists(filepath.Join(old, "version.txt")) || exists(filepath.Join(h.plugins, "cli")) {
		t.Fatal("changed something")
	}
}

func copyDir(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.Walk(from, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, path)
		target := filepath.Join(to, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, info.Mode())
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestInstallUsageErrors(t *testing.T) {
	h := newHarness(t)
	for _, c := range [][2]string{{"CLI", "latest"}, {"cli", ".."}, {"cli", "."}, {"cli", "-x"}, {"cli", ""}, {"con", "1"}} {
		if _, err := h.install(c[0], c[1]); !IsUsage(err) {
			t.Errorf("%v: %v", c, err)
		}
	}
}

// レジストリの優先順位と規則の選択。
func TestLookup(t *testing.T) {
	h := newHarness(t)
	h.installCLI()
	localPath := filepath.Join(h.tmp, "plugins.json")
	local := fileURL(localPath)
	write := func(path, body string) {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	extra := func(name, path string) string {
		return `{"registry_version":1,"plugins":{"` + name + `":{"manifests":[{"match":"*","path":"` + path + `"}]}}}`
	}
	// 既定のレジストリの名前は上書きできない。
	write(localPath, extra("cli", "https://example.invalid/{tag}.json"))
	o := h.options()
	o.Registries = []string{local}
	entry, source, err := o.lookup("cli")
	if err != nil || source != "default" || entry.Manifests[0].Path != h.url("/cli/latest/"+edition.Command+".json") {
		t.Fatalf("%v %s %v", entry, source, err)
	}

	// 名前が見つかる前に取得できないレジストリがあれば、その時点で失敗とする（後に
	// 名前があっても）。
	h.serve("/registry.json", []byte(extra("other", h.url("/other/{tag}/"+edition.Command+".json"))))
	o.Registries = []string{h.url("/missing.json"), h.url("/registry.json")}
	if _, _, err := o.lookup("other"); err == nil {
		t.Fatal("should fail on the missing registry")
	}
	// 先に見つかった名前を使用する。
	write(localPath, extra("other", "https://example.invalid/{tag}.json"))
	o.Registries = []string{h.url("/registry.json"), local}
	if _, source, err := o.lookup("other"); err != nil || source != h.url("/registry.json") {
		t.Fatalf("%s %v", source, err)
	}
	// https:// で取得したレジストリはローカル環境のファイルを指せない。
	h.serve("/local.json", []byte(extra("other", fileURL(filepath.Join(h.tmp, "{tag}.json")))))
	o.Registries = []string{h.url("/local.json")}
	if _, _, err := o.lookup("other"); err == nil {
		t.Fatal("a remote registry should not refer to a path")
	}
	// 見つからない名前。
	o.Registries = nil
	if _, _, err := o.lookup("nowhere"); err == nil {
		t.Fatal("should fail")
	}
}

// 合致した規則のマニフェストが取得できなければ、次の規則へ進まずに失敗とする。{tag} のある規則で
// マニフェストのタグが異なれば失敗とする。
func TestInstallRuleSelection(t *testing.T) {
	h := newHarness(t)
	h.installCLI()
	registryPath := fileURL(filepath.Join(h.tmp, "plugins.json"))
	os.WriteFile(filepath.Join(h.tmp, "plugins.json"), []byte(`{"registry_version":1,"plugins":{"other":{"manifests":[`+
		`{"match":"stable","path":"`+h.url("/other/missing.json")+`"},`+
		`{"match":"*","path":"`+h.url("/other/{tag}/"+edition.Command+".json")+`"}]}}}`), 0o644)
	o := h.options()
	o.Registries = []string{registryPath}
	h.publish(release{name: "other", tag: "stable"})
	if _, err := Install(o, "other", "stable", false); err == nil || !strings.Contains(err.Error(), "missing.json") {
		t.Fatal(err)
	}
	// /other/o2/vw2026.json にタグ o1 のマニフェストを配置する。
	h.publish(release{name: "other", tag: "o1"})
	h.mu.Lock()
	h.files["/other/o2/"+edition.Command+".json"] = h.files["/other/o1/"+edition.Command+".json"]
	h.mu.Unlock()
	if _, err := Install(o, "other", "o2", false); err == nil || !strings.Contains(err.Error(), `"o1"`) {
		t.Fatal(err)
	}
	// インストールの記録には、渡したレジストリの URL をそのまま保持する。
	result, err := Install(o, "other", "o1", false)
	if err != nil || result.Registry != registryPath {
		t.Fatalf("%+v %v", result, err)
	}
}

// マニフェストに現在のターゲットが無ければ、何も変更せずに失敗とする。
func TestInstallUnsupportedTarget(t *testing.T) {
	h := newHarness(t)
	h.publish(release{name: "cli", tag: "c1"})
	o := h.options()
	o.Target = "windows-x64"
	if _, err := Install(o, "cli", "c1", false); err == nil || !strings.Contains(err.Error(), "windows-x64") {
		t.Fatal(err)
	}
}

// ローカル環境のファイル（file:// の URL）のマニフェストと資産も取得できる（社内の
// ファイル共有など）。空白は %20。
func TestInstallFromPaths(t *testing.T) {
	h := newHarness(t)
	h.installCLI()
	zip := makeZip(t, []entry{{name: "local.vwlibrary/x", body: "m"}, {name: "version.txt", body: "l1"}})
	dir := filepath.Join(h.tmp, "a b")
	os.Mkdir(dir, 0o755)
	zipPath := filepath.Join(dir, "local.zip")
	os.WriteFile(zipPath, zip, 0o644)
	sum := sha256Hex(zip)
	os.WriteFile(filepath.Join(dir, "l1.json"), []byte(`{"manifest_version":1,"tag":"l1","targets":{"`+testTarget+`":{"asset":`+
		jsonString(fileURL(zipPath))+`,"sha256":"`+sum+`"}}}`), 0o644)
	registryPath := filepath.Join(dir, "plugins.json")
	os.WriteFile(registryPath, []byte(`{"registry_version":1,"plugins":{"local":{"manifests":[{"match":"*","path":`+
		jsonString(strings.Replace(fileURL(filepath.Join(dir, "x.json")), "x.json", "{tag}.json", 1))+`}]}}}`), 0o644)
	o := h.options()
	o.Registries = []string{fileURL(registryPath)}
	result, err := Install(o, "local", "l1", false)
	if err != nil || result.Outcome != outcomeInstalled || result.Hook != nil || h.installedVersion("local") != "l1" {
		t.Fatalf("%+v %v", result, err)
	}
}

func jsonString(s string) string {
	data, _ := json.Marshal(s)
	return string(data)
}

// Default を渡さなければ、CLI に埋め込んだ既定のレジストリを検索する。
func TestLookupUsesTheEmbeddedRegistry(t *testing.T) {
	o := Options{}
	entry, source, err := o.lookup("cli")
	if err != nil || source != registry.DefaultName || !strings.Contains(entry.Manifests[0].Path, "github.com") {
		t.Fatalf("%v %s %v", entry, source, err)
	}
}
