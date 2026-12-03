package install

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/edition"
	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/fakeplugin"
	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/registry"
	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/spool"
)

// testTarget はテストが使用するターゲット。配置のコードはターゲットからモジュールの拡張子を
// 決定するのみであり、実行中の OS に依存しない（フックの sh は TestHookHelper に差し替える）。
const testTarget = "macos-arm64"

// hookPlan は擬似フック（TestHookHelper）が行うこと。zip の中のフックのファイルに JSON で記述する。
type hookPlan struct {
	// 標準出力に書き込むもの
	Stdout string `json:"stdout"`
	// 標準出力に書き込むバイト列（不正な UTF-8 を書き込むため。JSON の文字列では記述できない）
	Raw []byte `json:"raw,omitempty"`
	// 終了コード
	Exit int `json:"exit"`
	// 引数・作業ディレクトリ・フックの変数（いずれの版の VW<4 桁>_HOOK_* も）を JSON で追記する
	// （1 回につき 1 行）ファイル
	Record string `json:"record,omitempty"`
	// 実行を開始したら作成するファイル
	Signal string `json:"signal,omitempty"`
	// 作成されるまで待機するファイル（テストがロックを取得するのを待機する）
	Await string `json:"await,omitempty"`
	// 標準出力と標準エラーを継承した子を背後に残す。子はこのファイルが作成されるまで待機し、
	// 終了する前に <このファイル>.done を作成する（TestHookLinger）
	Linger string `json:"linger,omitempty"`
}

// hookRun は擬似フックが 1 回実行されたときの記録。
type hookRun struct {
	Args []string          `json:"args"`
	Dir  string            `json:"dir"`
	Env  map[string]string `json:"env"`
}

// TestMain は、擬似フック（このテストの実行ファイル）を -race でビルドした場合に、終了する前の待機
// （既定で 1 秒）を無くす。フックは何度も実行されるので、待機がテストの時間の大半を占めるため。
func TestMain(m *testing.M) {
	if _, ok := os.LookupEnv("GORACE"); !ok {
		os.Setenv("GORACE", "atexit_sleep_ms=0")
	}
	os.Exit(m.Run())
}

// TestHookHelper は擬似フックとして実行される（Options.Interpreters の sh をこのテストの
// 実行ファイルに差し替える）。テストとして実行された場合（-- の後が無い）は何もしない。sh の無い
// Windows でも同じフックを実行するため。
func TestHookHelper(t *testing.T) {
	args := os.Args
	at := -1
	for i, arg := range args {
		if arg == "--" {
			at = i
			break
		}
	}
	if at < 0 || at+1 >= len(args) {
		return
	}
	data, err := os.ReadFile(args[at+1])
	if err != nil {
		os.Stderr.WriteString(err.Error())
		os.Exit(99)
	}
	var plan hookPlan
	if err := json.Unmarshal(data, &plan); err != nil {
		os.Stderr.WriteString(err.Error())
		os.Exit(99)
	}
	if plan.Record != "" {
		dir, _ := os.Getwd()
		run := hookRun{Args: args[at+2:], Dir: dir, Env: map[string]string{}}
		for _, kv := range os.Environ() {
			if name, value, _ := strings.Cut(kv, "="); isHookVar(name) {
				run.Env[name] = value
			}
		}
		line, _ := json.Marshal(run)
		file, _ := os.OpenFile(plan.Record, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
		file.Write(append(line, '\n'))
		file.Close()
	}
	if plan.Signal != "" {
		os.WriteFile(plan.Signal, nil, 0o600)
	}
	if plan.Await != "" {
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if _, err := os.Stat(plan.Await); err == nil {
				break
			}
		}
	}
	if plan.Linger != "" {
		child := exec.Command(os.Args[0], "-test.run=^TestHookLinger$")
		child.Env = append(os.Environ(), edition.EnvPrefix+"TEST_LINGER="+plan.Linger)
		// 作業ディレクトリをプラグインのフォルダの外にする（Windows で、テストの後処理が
		// 削除できなくならないように）。
		child.Dir = os.TempDir()
		child.Stdout = os.Stdout
		child.Stderr = os.Stderr
		child.Start()
	}
	os.Stdout.WriteString(plan.Stdout)
	os.Stdout.Write(plan.Raw)
	os.Exit(plan.Exit)
}

// TestHookLinger は、フックが背後に残す子として実行される（VW2026_TEST_LINGER のファイルが
// 作成されるまで待機し、終了する前に <そのファイル>.done を作成する）。テストとして実行された場合
// （環境変数が無い）は何もしない。
func TestHookLinger(t *testing.T) {
	release := os.Getenv(edition.EnvPrefix + "TEST_LINGER")
	if release == "" {
		return
	}
	for deadline := time.Now().Add(60 * time.Second); !exists(release) && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	os.WriteFile(release+".done", nil, 0o600)
}

// harness は一時ディレクトリの <Plug-Ins>・<Work> と、リリースを配信する擬似 HTTPS サーバー。
type harness struct {
	t       *testing.T
	tmp     string
	plugins string
	work    string
	server  *httptest.Server
	def     *registry.Registry

	mu    sync.Mutex
	files map[string][]byte
	hits  map[string]int
	// パスを配信する直前に呼び出す（ロックを取得するなど）
	before map[string]func()
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	tmp := t.TempDir()
	h := &harness{
		t:       t,
		tmp:     tmp,
		plugins: filepath.Join(tmp, "Plug-Ins"),
		work:    filepath.Join(tmp, "work"),
		files:   map[string][]byte{},
		hits:    map[string]int{},
		before:  map[string]func(){},
	}
	if err := os.MkdirAll(h.plugins, 0o755); err != nil {
		t.Fatal(err)
	}
	h.server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		data, ok := h.files[r.URL.Path]
		h.hits[r.URL.Path]++
		before := h.before[r.URL.Path]
		h.mu.Unlock()
		if before != nil {
			before()
		}
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(data)
	}))
	t.Cleanup(h.server.Close)
	// 既定のレジストリの代替。cli と demo を、latest は定められた場所、それ以外はタグで指す。
	def, err := registry.Parse([]byte(`{"registry_version":1,"plugins":{`+
		`"cli":{"manifests":[{"match":"latest","path":"`+h.url("/cli/latest/"+edition.Command+".json")+`"},`+
		`{"match":"*","path":"`+h.url("/cli/{tag}/"+edition.Command+".json")+`"}]},`+
		`"demo":{"manifests":[{"match":"latest","path":"`+h.url("/demo/latest/"+edition.Command+".json")+`"},`+
		`{"match":"*","path":"`+h.url("/demo/{tag}/"+edition.Command+".json")+`"}]}}}`), true)
	if err != nil {
		t.Fatal(err)
	}
	h.def = def
	return h
}

func (h *harness) url(path string) string {
	return h.server.URL + path
}

func (h *harness) serve(path string, data []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.files[path] = data
}

func (h *harness) hit(path string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.hits[path]
}

func (h *harness) onGet(path string, f func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.before[path] = f
}

func (h *harness) options() Options {
	return Options{
		PluginsDir:   h.plugins,
		WorkDir:      h.work,
		Default:      h.def,
		Target:       testTarget,
		Client:       h.server.Client(),
		Stderr:       testWriter{h.t},
		Interpreters: map[string][]string{"sh": {os.Args[0], "-test.run=^TestHookHelper$", "--"}},
	}
}

// capturing は、標準エラーを蓄積する Options と、蓄積した内容を返す（文言を検証するテストのため）。
func (h *harness) capturing() (Options, *bytes.Buffer) {
	var stderr bytes.Buffer
	o := h.options()
	o.Stderr = &stderr
	return o, &stderr
}

type testWriter struct {
	t *testing.T
}

func (w testWriter) Write(p []byte) (int, error) {
	w.t.Logf("hook stderr: %s", p)
	return len(p), nil
}

// entry は zip の項目 1 つ。
type entry struct {
	name string
	body string
	mode fs.FileMode
}

func makeZip(t *testing.T, entries []entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, e := range entries {
		header := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		mode := e.mode
		if mode == 0 {
			mode = 0o644
		}
		header.SetMode(mode)
		f, err := w.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// release は 1 つのリリース。
type release struct {
	name string
	tag  string
	// 既定の項目（モジュール・版のファイル・フック）の代わりに使用する項目
	entries []entry
	// 既定の項目に追加する項目
	extra []entry
	// フックの計画。nil なら {"stdout":"{\"ran\":\"<kind>\"}"} で記録を runs に書き込む
	install   *hookPlan
	uninstall *hookPlan
	// マニフェストのフック。nil なら hooks/install.hook と hooks/uninstall.hook を sh で
	hooks *registry.Hooks
	// マニフェストの sha256 を書き換える
	sha string
	// latest としても配信する
	latest bool
	// マニフェストの live（nil なら記述しない）
	live *registry.Live
}

// runs はフックの記録のファイル。
func (h *harness) runs(name string) string {
	return filepath.Join(h.tmp, name+"-hooks.jsonl")
}

// hookRuns はフックが実行された記録を返す。
func (h *harness) hookRuns(name string) []hookRun {
	h.t.Helper()
	data, err := os.ReadFile(h.runs(name))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		h.t.Fatal(err)
	}
	var runs []hookRun
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var run hookRun
		if err := json.Unmarshal([]byte(line), &run); err != nil {
			h.t.Fatal(err)
		}
		runs = append(runs, run)
	}
	return runs
}

func planJSON(t *testing.T, plan hookPlan) string {
	data, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// publish はリリースの zip とマニフェストを配信し、zip のパスを返す。
func (h *harness) publish(r release) string {
	h.t.Helper()
	install := hookPlan{Stdout: `{"ran":"install","tag":"` + r.tag + `"}`, Record: h.runs(r.name)}
	if r.install != nil {
		install = *r.install
	}
	uninstall := hookPlan{Stdout: `{"ran":"uninstall"}`, Record: h.runs(r.name)}
	if r.uninstall != nil {
		uninstall = *r.uninstall
	}
	entries := r.entries
	if entries == nil {
		entries = []entry{
			{name: r.name + ".vwlibrary/Contents/MacOS/" + r.name, body: "module " + r.tag, mode: 0o755},
			{name: "version.txt", body: r.tag},
			{name: "bin/" + edition.Command, body: "cli " + r.tag, mode: 0o755},
			{name: "hooks/install.hook", body: planJSON(h.t, install)},
			{name: "hooks/uninstall.hook", body: planJSON(h.t, uninstall)},
		}
	}
	data := makeZip(h.t, append(append([]entry{}, entries...), r.extra...))
	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])
	if r.sha != "" {
		sha = r.sha
	}
	hooks := registry.Hooks{Install: []string{"sh", "hooks/install.hook"}, Uninstall: []string{"sh", "hooks/uninstall.hook"}}
	if r.hooks != nil {
		hooks = *r.hooks
	}
	zipPath := "/" + r.name + "/" + r.tag + "/" + r.name + "-" + testTarget + ".zip"
	target := map[string]any{"asset": h.url(zipPath), "sha256": sha, "hooks": hooks}
	if r.live != nil {
		target["live"] = r.live
	}
	manifest, err := json.Marshal(map[string]any{
		"manifest_version": 1,
		"tag":              r.tag,
		"targets":          map[string]any{testTarget: target},
	})
	if err != nil {
		h.t.Fatal(err)
	}
	h.serve(zipPath, data)
	h.serve("/"+r.name+"/"+r.tag+"/"+edition.Command+".json", manifest)
	if r.latest {
		h.serve("/"+r.name+"/latest/"+edition.Command+".json", manifest)
	}
	return zipPath
}

// install は Install を実行する。
func (h *harness) install(name, tag string) (*InstallResult, error) {
	h.t.Helper()
	return Install(h.options(), name, tag, false)
}

// mustInstall はリリースを配信してインストールする。
func (h *harness) mustInstall(r release) *InstallResult {
	h.t.Helper()
	h.publish(r)
	result, err := h.install(r.name, r.tag)
	if err != nil {
		h.t.Fatalf("install %s@%s: %v", r.name, r.tag, err)
	}
	return result
}

// installedVersion は <Plug-Ins>/<name>/version.txt（インストールされている版）。無ければ空。
func (h *harness) installedVersion(name string) string {
	data, err := os.ReadFile(filepath.Join(h.plugins, name, "version.txt"))
	if err != nil {
		return ""
	}
	return string(data)
}

// cliSpool は <Plug-Ins>/cli/spool/（インストールされた cli のプラグインがロックを取得する場所）。
func (h *harness) cliSpool() string {
	return filepath.Join(h.plugins, cliName, spool.SpoolDirName)
}

// holdLock は <Plug-Ins>/cli/spool/ のロックを取得する（Vectorworks が実行中である）。
func (h *harness) holdLock() func() {
	dir := h.cliSpool()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		h.t.Fatal(err)
	}
	return fakeplugin.HoldLock(h.t, dir)
}

// lockingHook は、plan に、実行を開始したら合図を出し、テストがロックを取得するまで待機すること
// （Signal・Await）を追加する。フックの間に Vectorworks が起動したことにするテストが、
// lockWhenHookStarts と組にして使用する。
func (h *harness) lockingHook(plan hookPlan) *hookPlan {
	plan.Signal, plan.Await = h.hookSignals()
	return &plan
}

// hookSignals は、フックが実行を開始したら作成するファイルと、テストがロックを取得したら作成する
// ファイル（lockingHook と lockWhenHookStarts が同じものを使用する）。
func (h *harness) hookSignals() (signal, await string) {
	return filepath.Join(h.tmp, "hook-started"), filepath.Join(h.tmp, "locked")
}

// lockWhenHookStarts は、lockingHook のフックの合図を待機してスプール dir のロックを取得し、
// フックに通知する。done は終了したら閉じる。unlock はロックを解放する（Vectorworks の終了。done の
// 後で呼び出す。呼び出さなければテストの終了時に解放する）。
//
// 以前の回の合図のファイルは先に削除する（残存していると、フックを待機せずに取得してしまう）。
// 10 秒待機しても合図が無ければ（フックが実行されなかった）、取得せずにテストを失敗とする。ロックを
// 取得できなければ、テストを失敗とする（ゴルーチンの内部であるため t.Fatal ではなく t.Error）。
// いずれの経路でも、フックが待機するファイルを書き込んでから終了する（フックを停止させない）。
func (h *harness) lockWhenHookStarts(dir string) (done <-chan struct{}, unlock func()) {
	signal, await := h.hookSignals()
	os.Remove(signal)
	os.Remove(await)
	finished := make(chan struct{})
	var release func()
	go func() {
		defer close(finished)
		defer os.WriteFile(await, nil, 0o600)
		for deadline := time.Now().Add(10 * time.Second); !exists(signal) && time.Now().Before(deadline); {
			time.Sleep(10 * time.Millisecond)
		}
		if !exists(signal) {
			h.t.Error("the hook did not start within 10 seconds")
			return
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			h.t.Error(err)
			return
		}
		var err error
		if release, err = fakeplugin.TryHoldLock(dir); err != nil {
			h.t.Errorf("hold the lock in %s: %v", dir, err)
		}
	}()
	unlock = func() {
		<-finished
		if release != nil {
			release()
		}
	}
	h.t.Cleanup(unlock)
	return finished, unlock
}

// snapshot はディレクトリの内容（相対パス → 内容。ディレクトリは "/"）。スプールの内部は除外する。
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) && path == dir {
				return filepath.SkipDir
			}
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if d.Name() == spool.SpoolDirName {
				return filepath.SkipDir
			}
			files[rel] = "/"
			return nil
		}
		// シンボリックリンクは、たどらずにリンク先を保持する（リンクを削除した・差し替えたことも
		// 比較できる）。
		if d.Type()&fs.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			files[rel] = "-> " + target
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[rel] = string(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func sameSnapshot(t *testing.T, before, after map[string]string) {
	t.Helper()
	for path, body := range before {
		if got, ok := after[path]; !ok || got != body {
			t.Errorf("%s changed (%q -> %q, present %v)", path, body, got, ok)
		}
	}
	for path := range after {
		if _, ok := before[path]; !ok {
			t.Errorf("%s appeared", path)
		}
	}
}

// fileURL は、絶対パス path を指す file:// の URL（Windows は file:///C:/…。空白などは
// %XX にする）。
func fileURL(path string) string {
	slashed := filepath.ToSlash(path)
	if !strings.HasPrefix(slashed, "/") {
		slashed = "/" + slashed
	}
	return (&url.URL{Scheme: "file", Path: slashed}).String()
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// installCLI は <Plug-Ins>/cli/ にインストールした cli を作成する（cli 以外をインストールする
// テストの前提）。
func (h *harness) installCLI() {
	h.t.Helper()
	h.mustInstall(release{name: "cli", tag: "c1"})
}
