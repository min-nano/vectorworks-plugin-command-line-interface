package install

import (
	"archive/zip"
	"bytes"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/edition"
	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/registry"
)

// 実際の sh（mac）と powershell（Windows）でフックを実行する（Interpreters を差し替えない）。
// 実行するものは OS の定められた場所のものであり、PATH から探索しない。
func TestRealInterpreter(t *testing.T) {
	h := newHarness(t)
	hooks := registry.Hooks{Install: []string{"sh", "hooks/install.sh", "x y"}}
	script := entry{name: "hooks/install.sh", body: `printf '{"arg":"%s","tag":"%s"}' "$1" "$` + edition.EnvPrefix + `HOOK_TAG"` + "\n"}
	want := `{"arg":"x y","tag":"r1"}`
	if runtime.GOOS == "windows" {
		hooks = registry.Hooks{Install: []string{"powershell", "hooks/install.ps1", "x y"}}
		script = entry{name: "hooks/install.ps1", body: `[Console]::Out.Write('{"arg":"' + $args[0] + '","tag":"' + $env:` + edition.EnvPrefix + `HOOK_TAG + '"}')`}
	}
	h.publish(release{name: "cli", tag: "r1", hooks: &hooks, entries: []entry{
		{name: "cli.vwlibrary/x", body: "m"},
		script,
	}})
	o := h.options()
	o.Interpreters = nil
	result, err := Install(o, "cli", "r1", false)
	if err != nil || string(result.Hook) != want {
		t.Fatalf("%+v %v", result, err)
	}
}

// sh のフックは Windows で、powershell のフックは mac で実行されない（失敗として巻き戻す）。
func TestInterpreterOfAnotherOS(t *testing.T) {
	o := Options{}
	other := "powershell"
	if runtime.GOOS == "windows" {
		other = "sh"
	}
	if _, err := o.interpreter(other); err == nil {
		t.Fatalf("%s should not run on %s", other, runtime.GOOS)
	}
}

// 転送には追従するが、転送先も https:// に限定する。200 以外は失敗とする。
func TestOpenRefusesRedirectsAndErrors(t *testing.T) {
	h := newHarness(t)
	h.serve("/ok.json", []byte("{}"))
	mux := http.NewServeMux()
	mux.HandleFunc("/to-http", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://example.invalid/x", http.StatusFound)
	})
	mux.HandleFunc("/to-ok", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, h.url("/ok.json"), http.StatusFound)
	})
	mux.HandleFunc("/big", func(w http.ResponseWriter, r *http.Request) {
		w.Write(make([]byte, maxDocument+1))
	})
	inner := h.server.Config.Handler
	h.server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pattern := mux.Handler(r); pattern != "" {
			mux.ServeHTTP(w, r)
			return
		}
		inner.ServeHTTP(w, r)
	})
	o := h.options()
	if data, err := o.fetch(h.url("/to-ok")); err != nil || string(data) != "{}" {
		t.Fatalf("an https redirect should be followed: %q %v", data, err)
	}
	for path, want := range map[string]string{
		"/to-http": "not https://",
		"/missing": "404",
		"/big":     "larger than",
	} {
		if _, err := o.fetch(h.url(path)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", path, err)
		}
	}
	for _, ref := range []string{"relative.json", "http://example.invalid/x"} {
		if _, err := o.fetch(ref); err == nil {
			t.Errorf("%s should be refused", ref)
		}
	}
	if err := o.download(h.url("/missing"), filepath.Join(t.TempDir(), "x.zip"), ""); err == nil {
		t.Error("download of a missing asset should fail")
	}
}

// --registry は https:// か file:// の URL のみ。パス・他の scheme・空・不正な file:// は使用方法の
// 誤り。
func TestCheckRegistry(t *testing.T) {
	for _, ref := range []string{"https://Example.com/R.json", fileURL(filepath.Join(t.TempDir(), "a b", "r.json"))} {
		if err := checkRegistry(ref); err != nil {
			t.Errorf("%s: %v", ref, err)
		}
	}
	for _, ref := range []string{"", "plugins.json", filepath.Join(t.TempDir(), "r.json"), "http://example.com/r.json",
		"HTTPS://example.com/r.json", "https://", "https:///r.json", "https://?x", "file:///r.json?x", "ftp://x/r.json"} {
		if err := checkRegistry(ref); !IsUsage(err) {
			t.Errorf("%q: %v", ref, err)
		}
	}
}

// 場所が判明しなければ、何も変更せずに失敗とする。<Plug-Ins>・<Work> は絶対パスのみ（相対の
// <Plug-Ins> は使用方法の誤り）とし、正規化した形で使用する。
func TestPlaces(t *testing.T) {
	o := Options{Target: testTarget}
	if _, err := Install(o, "cli", "latest", false); err == nil {
		t.Fatal("install without places should fail")
	}
	if _, err := Uninstall(o, "cli"); err == nil {
		t.Fatal("uninstall without places should fail")
	}
	dir := t.TempDir()
	if _, err := (&Options{PluginsDir: "Plug-Ins", WorkDir: dir}).places("cli"); !IsUsage(err) {
		t.Fatalf("a relative folder of plug-ins is wrong usage: %v", err)
	}
	if _, err := (&Options{PluginsDir: dir, WorkDir: "work"}).places("cli"); err == nil {
		t.Fatal("a relative work folder should fail")
	}
	p, err := (&Options{PluginsDir: filepath.Join(dir, "a", "..", "Plug-Ins"), WorkDir: filepath.Join(dir, "work") + string(filepath.Separator)}).places("cli")
	if err != nil || p.plugins != filepath.Join(dir, "Plug-Ins") || p.work != filepath.Join(dir, "work") {
		t.Fatalf("%+v %v", p, err)
	}
}

// インストール先にフォルダでないもの（利用者のファイル）が存在すれば、それに触れない。
func TestInstallRefusesAFile(t *testing.T) {
	h := newHarness(t)
	h.mustInstall(release{name: "cli", tag: "c1"})
	h.publish(release{name: "demo", tag: "d1"})
	path := filepath.Join(h.plugins, "demo")
	os.WriteFile(path, []byte("mine"), 0o644)
	if _, err := h.install("demo", "d1"); err == nil || !strings.Contains(err.Error(), "not a folder") {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); string(data) != "mine" {
		t.Fatal("changed the file")
	}
}

// 同じタグで記録のフックのファイルが存在しなくなっていれば、フックの失敗として何も変更しない。
func TestInstallSameTagWithoutTheHookFile(t *testing.T) {
	h := newHarness(t)
	h.mustInstall(release{name: "cli", tag: "c1"})
	os.Remove(filepath.Join(h.plugins, "cli", "hooks", "install.hook"))
	before := snapshot(t, h.plugins)
	if _, err := h.install("cli", "c1"); err == nil || !strings.Contains(err.Error(), "not a file") {
		t.Fatal(err)
	}
	sameSnapshot(t, before, snapshot(t, h.plugins))
}

// 展開を失敗とするもの: zip でないもの・ファイルでない項目・展開先の内部にとどまる ..（区切りの
// .. は名前に使用できない）・ファイルの項目の下の項目（フォルダを作成できない）・未知の圧縮方式の
// 項目（読み取れない）。
func TestExtractRefuses(t *testing.T) {
	for name, c := range map[string]struct {
		zip func(t *testing.T) []byte
		// want は誤りの文言に含まれるもの（いずれの理由で拒否したか）。
		want string
	}{
		"not a zip": {func(*testing.T) []byte { return []byte("not a zip") }, "not a zip"},
		"device": {func(t *testing.T) []byte {
			return makeZip(t, []entry{{name: "dev", mode: os.ModeDevice | 0o644}})
		}, "not a file"},
		"dot dot inside": {func(t *testing.T) []byte {
			return makeZip(t, []entry{{name: "a/../b", body: "x"}})
		}, "contains .."},
		"file under a file": {func(t *testing.T) []byte {
			return makeZip(t, []entry{{name: "a", body: "file"}, {name: "a/b", body: "x"}})
		}, "mkdir"},
		"unknown compression": {func(t *testing.T) []byte {
			var buf bytes.Buffer
			w := zip.NewWriter(&buf)
			f, err := w.CreateRaw(&zip.FileHeader{Name: "a", Method: 99})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.Write([]byte("x")); err != nil {
				t.Fatal(err)
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			return buf.Bytes()
		}, "unsupported compression algorithm"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "x.zip")
			os.WriteFile(path, c.zip(t), 0o644)
			if _, err := extract(path, filepath.Join(dir, "out")); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want an error containing %q, got %v", c.want, err)
			}
		})
	}
}

// 項目の中のディレクトリは作成する。
func TestExtractMakesFolders(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "folders.zip")
	os.WriteFile(path, makeZip(t, []entry{{name: "a/", mode: os.ModeDir | 0o755}, {name: "a/b/c", body: "c"}}), 0o644)
	out := filepath.Join(dir, "out")
	if _, err := extract(path, out); err != nil || !exists(filepath.Join(out, "a", "b", "c")) {
		t.Fatal(err)
	}
}

// uninstall の安全弁: モジュールが存在しない場合は、install で修正するよう示す。
func TestUninstallMissingModuleSaysHowToRepair(t *testing.T) {
	h := newHarness(t)
	h.installCLI()
	os.RemoveAll(filepath.Join(h.plugins, "cli", "cli.vwlibrary"))
	if _, err := Uninstall(h.options(), "cli"); err == nil || !strings.Contains(err.Error(), "run install to repair") {
		t.Fatal(err)
	}
}

// 以前の回の old/<name>/ が読み取れない記録のままで <Plug-Ins>/<name>/ も存在するなら、uninstall も
// 拒否する。
func TestUninstallRefusesUnreadableLeftover(t *testing.T) {
	h := newHarness(t)
	h.installCLI()
	old := filepath.Join(h.work, "old", "cli")
	os.MkdirAll(old, 0o700)
	if _, err := Uninstall(h.options(), "cli"); err == nil || !strings.Contains(err.Error(), old) {
		t.Fatal(err)
	}
	if !exists(filepath.Join(h.plugins, "cli")) || !exists(old) || exists(filepath.Join(h.work, "old", "cli.uninstalling")) {
		t.Fatal("changed something")
	}
}

// 標識が存在しても、old/<name>/ の記録が読み取れなければ続行しない。
func TestUninstallResumeNeedsAValidRecord(t *testing.T) {
	h := newHarness(t)
	h.installCLI()
	h.mustInstall(release{name: "demo", tag: "d1"})
	old := filepath.Join(h.work, "old", "demo")
	os.Rename(filepath.Join(h.plugins, "demo"), old)
	os.Remove(filepath.Join(old, RecordFile))
	os.WriteFile(filepath.Join(h.work, "old", "demo.uninstalling"), nil, 0o600)
	if _, err := Uninstall(h.options(), "demo"); err == nil || !strings.Contains(err.Error(), old) {
		t.Fatal(err)
	}
	if !exists(old) {
		t.Fatal("removed old")
	}
}

// <Work> に他のものが存在すれば、uninstall は <Work> を削除しない。<Plug-Ins> の直下のファイルや、
// 名前の異なる記録のフォルダは remaining に含めない。
func TestUninstallKeepsOtherThings(t *testing.T) {
	h := newHarness(t)
	h.installCLI()
	h.mustInstall(release{name: "demo", tag: "d1"})
	os.WriteFile(filepath.Join(h.plugins, "notes.txt"), nil, 0o644)
	copyDir(t, filepath.Join(h.plugins, "demo"), filepath.Join(h.plugins, "copy"))
	other := filepath.Join(h.work, "keep.txt")
	os.WriteFile(other, nil, 0o600)
	result, err := Uninstall(h.options(), "demo")
	if err != nil || strings.Join(result.Remaining, ",") != "cli" {
		t.Fatalf("%+v %v", result, err)
	}
	if !exists(other) {
		t.Fatal("removed something else in the work folder")
	}
	if names := installedIn(filepath.Join(h.tmp, "missing")); len(names) != 0 {
		t.Fatal(names)
	}
}

// 実行中の CLI がフォルダの外にあれば、退避しない。
func TestSidestepOutside(t *testing.T) {
	h := newHarness(t)
	h.installCLI()
	outside := filepath.Join(h.tmp, "elsewhere", edition.Command)
	os.MkdirAll(filepath.Dir(outside), 0o755)
	os.WriteFile(outside, nil, 0o700)
	o := h.options()
	o.Executable = outside
	if moved, err := o.sidestep(filepath.Join(h.plugins, "cli"), filepath.Join(h.work, "old")); err != nil || moved != nil {
		t.Fatalf("%+v %v", moved, err)
	}
	if !exists(outside) {
		t.Fatal("moved the CLI outside the folder")
	}
}

// 記録は、版・名前・出所・タグ・ターゲット・モジュールと正しいフックが揃った状態で読み取れる。
func TestReadRecordRefuses(t *testing.T) {
	for name, body := range map[string]string{
		"no version":       `{"name":"a","registry":"default","tag":"t","target":"macos-arm64","module":"a.vwlibrary"}`,
		"no module":        `{"record_version":1,"name":"a","registry":"default","tag":"t","target":"macos-arm64"}`,
		"bad tag":          `{"record_version":1,"name":"a","registry":"default","tag":"../x","target":"macos-arm64","module":"a.vwlibrary"}`,
		"bad hook":         `{"record_version":1,"name":"a","registry":"default","tag":"t","target":"macos-arm64","module":"a.vwlibrary","hooks":{"install":["sh","../x"]}}`,
		"not an object":    `[]`,
		"bad live":         `{"record_version":1,"name":"a","registry":"default","tag":"t","target":"macos-arm64","module":"a.vwlibrary","live":{"shell":"s","paths":["../x"]}}`,
		"bad live_pending": `{"record_version":1,"name":"a","registry":"default","tag":"t","target":"macos-arm64","module":"a.vwlibrary","live_pending":"../x"}`,
	} {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, RecordFile), []byte(body), 0o644)
		if _, err := readRecord(dir); err == nil {
			t.Errorf("%s: should not be readable", name)
		}
	}
}

// 名前が見つかる前の --registry が読み取れない（破損している）場合は、その時点で失敗とする。
func TestLookupBrokenRegistry(t *testing.T) {
	h := newHarness(t)
	broken := fileURL(filepath.Join(h.tmp, "broken.json"))
	os.WriteFile(filepath.Join(h.tmp, "broken.json"), []byte(`{"registry_version":1,"plugins":{"x":{"manifests":[]}}}`), 0o644)
	o := h.options()
	o.Registries = []string{broken}
	if _, _, err := o.lookup("other"); err == nil || !strings.Contains(err.Error(), broken) {
		t.Fatal(err)
	}
	// 不正な --registry は、既定のレジストリにある名前でも使用方法の誤りとする。
	o.Registries = []string{""}
	if _, err := Install(o, "cli", "c1", false); !IsUsage(err) {
		t.Fatal(err)
	}
}

// 記録の先頭の BOM は許容する（BOM を書き込むエディタで保存した記録も読み取る）。
func TestRecordWithBOM(t *testing.T) {
	h := newHarness(t)
	h.mustInstall(release{name: "cli", tag: "c1"})
	path := filepath.Join(h.plugins, "cli", RecordFile)
	data, _ := os.ReadFile(path)
	os.WriteFile(path, append([]byte("\xef\xbb\xbf"), data...), 0o644)
	if result, err := h.install("cli", "c1"); err != nil || result.Outcome != outcomeUpToDate {
		t.Fatalf("%+v %v", result, err)
	}
}

// ./ で始まる項目の zip（zip -r x.zip ./ が作成する）もインストールできる。
func TestInstallZipWithDotSlash(t *testing.T) {
	h := newHarness(t)
	h.installCLI()
	h.publish(release{name: "demo", tag: "d1", hooks: &registry.Hooks{}, entries: []entry{
		{name: "./", mode: fs.ModeDir | 0o755},
		{name: "./demo.vwlibrary/x", body: "m"},
		{name: "./version.txt", body: "d1"},
	}})
	if result, err := h.install("demo", "d1"); err != nil || result.Outcome != outcomeInstalled || h.installedVersion("demo") != "d1" {
		t.Fatalf("%+v %v", result, err)
	}
}
