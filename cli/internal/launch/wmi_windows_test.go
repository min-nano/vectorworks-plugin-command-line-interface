//go:build windows

package launch

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Windows では WMI で起動する。起動された側は Start を呼び出したプロセスの子とならず、その環境変数
// （ASCII 以外を含む値も）を引き継ぐ。実行ファイルの相対パスは、Start を呼び出したプロセスの
// 作業フォルダから解決し、起動された側の作業フォルダは実行ファイルのフォルダとなる。
func TestStartWMIStartsOutsideTheCaller(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "起動 する")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	exe := copyTestBinary(t, filepath.Join(bin, "helper.exe"))
	t.Cleanup(func() { removeWhenReleased(t, exe) })
	marker := filepath.Join(dir, "標識")
	t.Setenv(helperEnv, marker)
	t.Chdir(dir)
	if err := Start([]string{`bin\helper.exe`}); err != nil {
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
	// 親は WMI のプロバイダー（WmiPrvSE）である（このテストや、その子の PowerShell ではない）。
	if _, err := strconv.Atoi(lines[0]); err != nil {
		t.Fatalf("parent %q", lines[0])
	}
	out, err := exec.Command("tasklist", "/FI", "PID eq "+lines[0], "/NH", "/FO", "CSV").Output()
	if err != nil || !strings.Contains(strings.ToLower(string(out)), `"wmiprvse.exe"`) {
		t.Errorf("parent %s is not WmiPrvSE.exe: %q, %v", lines[0], out, err)
	}
	if !strings.EqualFold(lines[1], bin) {
		t.Errorf("working folder %q, want %q", lines[1], bin)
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
