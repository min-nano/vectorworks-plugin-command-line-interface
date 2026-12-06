//go:build windows

package launch

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Windows では WMI で起動する。起動された側は Start を呼び出したプロセスの子とならず、その環境変数
// （ASCII 以外を含む値も）を引き継ぐ。実行ファイルの相対パスは、Command が呼び出し元の作業
// フォルダから解決し、起動された側の作業フォルダは実行ファイルのフォルダとなる。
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
	argv, err := Command(`bin\helper.exe`)
	if err != nil {
		t.Fatal(err)
	}
	if err := Start(argv); err != nil {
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
	if dir, err := systemDirectory(syscall.MAX_PATH); err != nil || !filepath.IsAbs(dir) {
		t.Errorf("got %q, %v", dir, err)
	}
	// 領域が足りなければ誤りとする（途中までのパスを返さない）。
	if dir, err := systemDirectory(1); err == nil {
		t.Errorf("a 1-character buffer: got %q", dir)
	}
}

// システムフォルダを取得できなければ、PowerShell を探さずに失敗とする。
func TestStartWMIWithoutSystemFolder(t *testing.T) {
	original := systemFolder
	systemFolder = func() (string, error) { return "", errors.New("no system folder") }
	t.Cleanup(func() { systemFolder = original })
	err := startWMI([]string{`C:\vw.exe`})
	if err == nil || !strings.Contains(err.Error(), "no system folder") {
		t.Fatalf("got %v", err)
	}
}

// PowerShell が成功すれば出力を判定し、失敗した場合は、制約付き言語モード・時間切れ・スクリプトの
// 書き込んだ理由の順に判定し、CLIXML は示さない。
func TestWMIOutcome(t *testing.T) {
	if err := wmiOutcome("vw.exe", "0 1234", nil, "", false); err != nil {
		t.Errorf("success: %v", err)
	}
	exitCode := func(code string) error {
		err := exec.Command("cmd.exe", "/c", "exit "+code).Run()
		if err == nil {
			t.Fatalf("exit %s: want an error", code)
		}
		return err
	}
	restricted, failed := exitCode("3"), exitCode("1")
	for _, c := range []struct {
		err      error
		stderr   string
		timedOut bool
		want     string
		not      string
	}{
		{restricted, "", true, "constrained language mode", ""},
		{failed, "Access denied", true, "did not answer", "Access denied"},
		{failed, "Access denied", false, "exit status 1: Access denied", ""},
		{failed, "#< CLIXML\n<Objs/>", false, "exit status 1", "CLIXML"},
		{failed, " ", false, "exit status 1", ""},
	} {
		got := wmiOutcome("vw.exe", "", c.err, c.stderr, c.timedOut).Error()
		if !strings.Contains(got, c.want) || (c.not != "" && strings.Contains(got, c.not)) {
			t.Errorf("%q, %v: got %q, want %q without %q", c.stderr, c.timedOut, got, c.want, c.not)
		}
	}
}
