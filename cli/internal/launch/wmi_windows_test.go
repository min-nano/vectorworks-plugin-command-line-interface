//go:build windows

package launch

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Windows では WMI で起動する。起動された側は Start を呼び出したプロセスの子とならず、その環境変数
// （ASCII 以外を含む値も）と作業フォルダを引き継ぐ。実行ファイルの相対パスは、Start を呼び出した
// プロセスの作業フォルダから解決する。
func TestStartWMIStartsOutsideTheCaller(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "起動 する")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	exe := copyTestBinary(t, filepath.Join(dir, "helper.exe"))
	t.Cleanup(func() { removeWhenReleased(t, exe) })
	marker := filepath.Join(dir, "標識")
	t.Setenv(helperEnv, marker)
	t.Chdir(dir)
	if err := Start([]string{`.\` + filepath.Base(exe)}); err != nil {
		t.Fatal(err)
	}
	// 標識は書き込みの途中で読み取りうるので、最後の改行まで揃うまで待機する。
	deadline := time.Now().Add(10 * time.Second)
	var lines []string
	for {
		if data, err := os.ReadFile(marker); err == nil && strings.Count(string(data), "\n") == 2 {
			lines = strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the started process did not run")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if ppid, err := strconv.Atoi(lines[0]); err != nil || ppid == os.Getpid() {
		t.Errorf("parent %q: want a process other than this test (%d)", lines[0], os.Getpid())
	}
	if !strings.EqualFold(lines[1], dir) {
		t.Errorf("working folder %q, want %q", lines[1], dir)
	}
}

func TestWMIResult(t *testing.T) {
	if err := wmiResult("vw.exe", "0 1234"); err != nil {
		t.Errorf("success: %v", err)
	}
	for out, want := range map[string]string{
		"9 ":   "returned 9 (path not found)",
		"42 ":  "returned 42 (unknown)",
		"":     "no result",
		"oops": "unexpected result",
	} {
		if err := wmiResult("vw.exe", out); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", out, err, want)
		}
	}
}

func TestCommandLine(t *testing.T) {
	exe := `C:\Program Files\VW2026\Vectorworks2026.exe`
	want := `"` + exe + `" plain "with space" "say \"hi\""`
	if got := commandLine([]string{exe, "plain", "with space", `say "hi"`}); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestSystemDirectory(t *testing.T) {
	if dir, err := systemDirectory(); err != nil || !filepath.IsAbs(dir) {
		t.Errorf("got %q, %v", dir, err)
	}
}

// WMI で起動できなければ直接起動する（起動された側は Start を呼び出したプロセスの子となる）。
func TestStartFallsBackWhenWMIFails(t *testing.T) {
	stubWMI(t, errors.New("blocked by a policy"))
	exe := copyTestBinary(t, filepath.Join(t.TempDir(), "helper.exe"))
	t.Cleanup(func() { removeWhenReleased(t, exe) })
	marker := filepath.Join(t.TempDir(), "started")
	t.Setenv(helperEnv, marker)
	if err := Start([]string{exe}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if data, err := os.ReadFile(marker); err == nil && strings.Count(string(data), "\n") == 2 {
			if ppid, _ := strconv.Atoi(strings.SplitN(string(data), "\n", 2)[0]); ppid != os.Getpid() {
				t.Errorf("parent %d, want this test (%d)", ppid, os.Getpid())
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the started process did not run")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// WMI が上限までに応答しなければ、WMI が起動を受け付けた可能性があるので、直接は起動しない。
func TestStartDoesNotFallBackOnTimeout(t *testing.T) {
	stubWMI(t, fmt.Errorf("%w: test", errWMITimeout))
	exe := copyTestBinary(t, filepath.Join(t.TempDir(), "helper.exe"))
	marker := filepath.Join(t.TempDir(), "started")
	t.Setenv(helperEnv, marker)
	if err := Start([]string{exe}); !errors.Is(err, errWMITimeout) {
		t.Fatalf("want the timeout, got %v", err)
	}
	time.Sleep(2 * time.Second)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("started it directly")
	}
}

// stubWMI は、WMI での起動を err を返すものに差し替える。
func stubWMI(t *testing.T, err error) {
	t.Helper()
	original := wmiStart
	wmiStart = func([]string) error { return err }
	t.Cleanup(func() { wmiStart = original })
}
