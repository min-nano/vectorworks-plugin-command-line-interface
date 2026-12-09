package launch

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/edition"
)

// helperEnv が設定されていれば、テストの実行ファイルは Start に起動される側として振る舞い、
// 指定されたファイルに親のプロセス ID と作業フォルダを 1 行ずつ（いずれも改行で終える）書き込んで直ちに
// 終了する（TestMain）。
const helperEnv = edition.EnvPrefix + "LAUNCH_TEST_MARKER"

// helperFailEnv が設定されていれば、起動される側は標識を書き込んだ後、その値を標準エラーに書き込んで
// コード 1 で終了する（失敗する open の代替。空白のみならば、文言の無い失敗）。
const helperFailEnv = edition.EnvPrefix + "LAUNCH_TEST_FAIL"

// helperOrphanEnv が設定されていれば、起動される側は、その値の時間の間待機する子のプロセスを、自身の標準エラーを
// 受け継がせて起動し、直ちに終了する（終了した後も、標準エラーを保持するプロセスが残る open の代替）。
const helperOrphanEnv = edition.EnvPrefix + "LAUNCH_TEST_ORPHAN"

// helperSleepEnv が設定されていれば、起動される側はその時間の間待機してから終了する。
const helperSleepEnv = edition.EnvPrefix + "LAUNCH_TEST_SLEEP"

func TestMain(m *testing.M) {
	if sleep, err := time.ParseDuration(os.Getenv(helperSleepEnv)); err == nil {
		time.Sleep(sleep)
		os.Exit(0)
	}
	if marker := os.Getenv(helperEnv); marker != "" {
		dir, _ := os.Getwd()
		_ = os.WriteFile(marker, []byte(fmt.Sprintf("%d\n%s\n", os.Getppid(), dir)), 0o600)
		if orphan := os.Getenv(helperOrphanEnv); orphan != "" {
			child := exec.Command(os.Args[0])
			child.Env = append(os.Environ(), helperSleepEnv+"="+orphan)
			child.Stderr = os.Stderr
			_ = child.Start()
			os.Exit(0)
		}
		if message := os.Getenv(helperFailEnv); message != "" {
			fmt.Fprintln(os.Stderr, message)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func writeFile(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCommandExplicitExecutable(t *testing.T) {
	exe := writeFile(t, filepath.Join(t.TempDir(), "fake-vw"))
	argv, err := Command(exe)
	if err != nil || !reflect.DeepEqual(argv, []string{exe}) {
		t.Fatalf("got %v, %v", argv, err)
	}
}

func TestCommandExplicitMustBeAFile(t *testing.T) {
	dir := t.TempDir()
	for _, app := range []string{filepath.Join(dir, "missing"), dir} {
		if argv, err := Command(app); err == nil {
			t.Errorf("%s: want an error, got %v", app, argv)
		}
	}
}

// Vectorworks の動作しない OS では、既定のものを起動しない。
func TestCommandUnsupportedOS(t *testing.T) {
	if argv, err := command("plan9", ""); err == nil {
		t.Fatalf("want an error, got %v", argv)
	}
}

// macOS の経路は計算機に依存しないので、いずれの OS でも検証する。
func TestCommandMac(t *testing.T) {
	argv, err := command("darwin", "")
	if err != nil || !reflect.DeepEqual(argv, []string{"/usr/bin/open", "-a", DefaultMacApp}) {
		t.Fatalf("got %v, %v", argv, err)
	}
	// .app は存在を確認せずに open -a へ渡す（open が探索する）。
	app := "/Applications/" + edition.Product + "/" + edition.Product + ".app/"
	argv, err = command("darwin", app)
	if err != nil || !reflect.DeepEqual(argv, []string{"/usr/bin/open", "-a", app}) {
		t.Fatalf("got %v, %v", argv, err)
	}
}

// Windows の経路は %ProgramFiles% と区切り文字に依存するので、Windows でのみ検証する。実行中の
// OS の既定の経路を Command で検証する（macOS は TestCommandMac が command で検証する）。
func TestCommandDefault(t *testing.T) {
	switch runtime.GOOS {
	case "darwin":
		argv, err := Command("")
		if err != nil || !reflect.DeepEqual(argv, []string{"/usr/bin/open", "-a", DefaultMacApp}) {
			t.Fatalf("got %v, %v", argv, err)
		}
	case "windows":
		root := t.TempDir()
		t.Setenv("ProgramFiles", root)
		if argv, err := Command(""); err == nil {
			t.Fatalf("not installed: want an error, got %v", argv)
		}
		// 後の候補のみがあれば後の候補を、両方あれば先の候補を起動する。
		second := writeFile(t, filepath.Join(root, defaultWindowsExes[1]))
		argv, err := Command("")
		if err != nil || !reflect.DeepEqual(argv, []string{second}) {
			t.Fatalf("second only: got %v, %v", argv, err)
		}
		first := writeFile(t, filepath.Join(root, defaultWindowsExes[0]))
		argv, err = Command("")
		if err != nil || !reflect.DeepEqual(argv, []string{first}) {
			t.Fatalf("both: got %v, %v", argv, err)
		}
	default:
		if argv, err := Command(""); err == nil {
			t.Fatalf("want an error on %s, got %v", runtime.GOOS, argv)
		}
	}
}

// Start は切り離して起動する。切り離しの指定（Setsid）や WMI の呼び出し（Windows）を誤ると
// 起動そのものが失敗するので、各 OS で実際に起動して検証する。
func TestStartDetaches(t *testing.T) {
	// テストの実行ファイルを別名で複製して起動する。Windows では同じ名前のプロセス
	// （このテスト自身）が動作していると、起動済みとみなして起動しないため。
	exe := copyTestBinary(t, filepath.Join(t.TempDir(), "helper"+exeSuffix()))
	// 切り離した側は標識を書き込んだ後に終了するが、その終了を待機できない（Start は解放する）。Windows では
	// 実行中のプロセスの実行ファイルを削除できず、TempDir の削除が失敗するため、終了するまで削除を再試行する
	// （t.Cleanup は登録の逆順に実行されるため、TempDir の削除より先に実行される）。
	t.Cleanup(func() { removeWhenReleased(t, exe) })
	marker := filepath.Join(t.TempDir(), "started")
	t.Setenv(helperEnv, marker)
	if err := Start([]string{exe}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(marker); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the started process did not run")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// macOS の open は終了を待機する。成功すれば成功とし（終了した時点で実行は完了している）、失敗すれば
// （アプリが見つからないなど）open の標準エラーの文言を付けて誤りを返す。open を、終了の仕方を指定できる
// テストの実行ファイルに差し替えて、いずれの OS でも検証する。
func TestStartWaitsForOpen(t *testing.T) {
	fake := copyTestBinary(t, filepath.Join(t.TempDir(), "open"+exeSuffix()))
	original := macOpen
	macOpen = fake
	t.Cleanup(func() { macOpen = original })
	argv, err := command("darwin", "")
	if err != nil || argv[0] != fake {
		t.Fatalf("got %v, %v", argv, err)
	}
	for _, message := range []string{"", "Unable to find application named 'Vectorworks'", " "} {
		marker := filepath.Join(t.TempDir(), "started")
		t.Setenv(helperEnv, marker)
		t.Setenv(helperFailEnv, message)
		err := Start(argv)
		// 終了を待機したならば、戻った時点で標識は書き込まれている。
		if _, statErr := os.Stat(marker); statErr != nil {
			t.Errorf("%q: returned before open finished", message)
		}
		switch {
		case message == "" && err != nil:
			t.Errorf("success: %v", err)
		case message != "" && (err == nil || !strings.Contains(err.Error(), message)):
			t.Errorf("failure: %v", err)
		case message == " " && strings.HasSuffix(err.Error(), ": "):
			// 文言の無い失敗は、コマンドと終了の状態のみを示す（空の文言を付けない）。
			t.Errorf("failure without a message: %q", err)
		}
	}
}

// open の終了を待機するのは open のみで、open の標準エラーを受け継いだ子のプロセスが残っていても戻る。
//
// 子は orphan の間残り、戻るまでの時間が limit を超えれば待機したとみなす。limit は orphan より短く、
// 起動の遅さより長くとる（Windows の CI では、複製した直後の実行ファイルの起動に 2〜4 秒かかることがあり、
// 子が 3 秒・上限が 2 秒では、待機していなくても失敗した）。orphan は removeWhenReleased の 10 秒より短くする
// （Windows では子が終了するまで実行ファイルを削除できないため）。
func TestStartDoesNotWaitForTheChildrenOfOpen(t *testing.T) {
	const orphan, limit = 8 * time.Second, 6 * time.Second
	fake := copyTestBinary(t, filepath.Join(t.TempDir(), "open"+exeSuffix()))
	t.Cleanup(func() { removeWhenReleased(t, fake) })
	original := macOpen
	macOpen = fake
	t.Cleanup(func() { macOpen = original })
	t.Setenv(helperEnv, filepath.Join(t.TempDir(), "started"))
	t.Setenv(helperOrphanEnv, orphan.String())
	start := time.Now()
	if err := Start([]string{fake, "-a", "Vectorworks"}); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > limit {
		t.Fatalf("waited for the child of open: %s", elapsed)
	}
}

// open の標準エラーを受け取る一時ファイルを作成できなくても、open を実行する（成功すれば成功とし、失敗すれば
// 文言を付けずに誤りを返す）。
func TestStartRunsOpenWithoutCapturingIt(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, missing)
	}
	if probe, err := os.CreateTemp("", "probe-*"); err == nil {
		_ = probe.Close()
		_ = os.Remove(probe.Name())
		t.Skip("the temporary folder does not follow TMPDIR, TMP or TEMP")
	}
	fake := copyTestBinary(t, filepath.Join(t.TempDir(), "open"+exeSuffix()))
	original := macOpen
	macOpen = fake
	t.Cleanup(func() { macOpen = original })
	for _, message := range []string{"", "Unable to find application named 'Vectorworks'"} {
		t.Setenv(helperEnv, filepath.Join(t.TempDir(), "started"))
		t.Setenv(helperFailEnv, message)
		err := Start([]string{fake, "-a", "Vectorworks"})
		switch {
		case message == "" && err != nil:
			t.Errorf("success: %v", err)
		case message != "" && (err == nil || strings.Contains(err.Error(), message)):
			t.Errorf("failure: %v", err)
		}
	}
}

// open を起動できなければ（存在しない）、コマンドを示して誤りを返す。
func TestStartReportsAnOpenThatCannotStart(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "open"+exeSuffix())
	original := macOpen
	macOpen = missing
	t.Cleanup(func() { macOpen = original })
	if err := Start([]string{missing, "-a", "Vectorworks 2026"}); err == nil ||
		!strings.Contains(err.Error(), `"Vectorworks 2026"`) {
		t.Fatalf("want an error naming the command, got %v", err)
	}
}

// 起動できなければ（実行ファイルが存在しない）、起動のエラーを返す。
func TestStartFailsForMissingExecutable(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing"+exeSuffix())
	if err := Start([]string{missing}); err == nil {
		t.Fatalf("want a start error, got %v", err)
	}
}

// Windows では、同一の実行ファイルが動作していれば起動せずに成功とする。このテスト自身が
// 動作している実行ファイルで検証する（誤って起動すると、起動された側は標識を書き込んで直ちに
// 終了する）。
func TestStartSkipsWhenRunningOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("windows only")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if !windowsRunning(self) {
		t.Fatal("windowsRunning does not see the running test binary")
	}
	marker := filepath.Join(t.TempDir(), "started")
	t.Setenv(helperEnv, marker)
	if err := Start([]string{self}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Second)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("started a second process")
	}
}

// removeWhenReleased は、path を削除できるまで（それを実行しているプロセスが終了するまで）再試行する。
func removeWhenReleased(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		err := os.Remove(path)
		if err == nil || os.IsNotExist(err) {
			return
		}
		if time.Now().After(deadline) {
			t.Errorf("cannot remove %s: %v", path, err)
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func exeSuffix() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}

func copyTestBinary(t *testing.T, dest string) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(self)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o700)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	return dest
}
