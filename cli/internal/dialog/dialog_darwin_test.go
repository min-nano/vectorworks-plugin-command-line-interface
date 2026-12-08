package dialog

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// axNotImplemented は AX を実装しないプロセス（窓を持たないテストのプロセス）が返す。
const axNotImplemented = -25208

// Vectorworks が動いていなければ ErrNotRunning（CI の計算機には Vectorworks が無い）。
func TestDarwinFindsNoVectorworks(t *testing.T) {
	if _, err := New().Find(); !errors.Is(err, ErrNotRunning) {
		t.Fatal(err)
	}
}

// 実行ファイルのパスでプロセスを探索する（自身のテストの実行ファイルを Vectorworks の代わりとする）。
func TestDarwinFindsTheProcessByPath(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	m := newMac(axLib{})
	m.app = executable
	if pid, err := m.Find(); err != nil || pid != os.Getpid() {
		t.Fatalf("%d %v", pid, err)
	}
}

// 許可が無ければ ErrNotPermitted、あれば自身を読む。テストのプロセスは窓を持たず AX を実装しないため、
// 許可のある計算機（GitHub の mac のランナー）では notImplemented の失敗となる。
func TestDarwinReadsOrReportsThePermission(t *testing.T) {
	_, dialogs, err := newMac(axLib{}).Dialogs(os.Getpid())
	notImplemented := err != nil && strings.Contains(err.Error(), fmt.Sprintf("AX error %d", axNotImplemented))
	if err != nil && !errors.Is(err, ErrNotPermitted) && !notImplemented {
		t.Fatal(err)
	}
	if err == nil && len(dialogs) != 0 {
		t.Fatalf("%+v", dialogs)
	}
}

// osascript は osascript のプロセスのダイアログを扱う System（Vectorworks の代わり）。
type osascript struct {
	*macSystem
	pid int
}

func (o osascript) Find() (int, error) { return o.pid, nil }

// 実際のモーダルのダイアログ（osascript の display dialog）を、文言とボタンを読み取り、cancel で押して
// 閉じる。押したボタンが osascript の結果になることで、本物の押下であることを確認する。許可の無い計算機
// では ErrNotPermitted となることのみを確認する。
func TestDarwinReadsAndPressesADialog(t *testing.T) {
	m := newMac(axLib{})
	if err := m.api.load(); err != nil {
		t.Fatal(err)
	}
	if !m.api.trusted() {
		if _, _, err := m.Dialogs(os.Getpid()); !errors.Is(err, ErrNotPermitted) {
			t.Fatal(err)
		}
		t.Skip("Accessibility is not granted")
	}
	// 閉じた後もプロセスを残す（終了したプロセスの窓は invalidUIElement 以外を返しうるため、閉じたことの
	// 確認は Vectorworks と同じく動作中のプロセスで行う）。キャンセルは -128 の失敗となる。
	cmd := exec.Command("osascript",
		"-e", "try",
		"-e", `display dialog "図面を保存しますか?" with title "Vectorworks" buttons {"キャンセル", "保存"} `+
			`default button "保存" cancel button "キャンセル"`,
		"-e", "on error number n",
		"-e", `log "cancelled " & n`,
		"-e", "end try",
		"-e", "delay 3")
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	defer func() { _ = cmd.Process.Kill() }()
	sys := osascript{macSystem: m, pid: cmd.Process.Pid}

	var list List
	var err error
	for deadline := time.Now().Add(30 * time.Second); ; {
		list, err = Read(sys)
		if (err == nil && len(list.Dialogs) > 0) || time.Now().After(deadline) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil || len(list.Dialogs) != 1 {
		t.Fatalf("dialogs: %+v %v", list, err)
	}
	d := list.Dialogs[0]
	if !d.Pressable || !strings.Contains(strings.Join(d.Text, "\n"), "図面を保存しますか?") {
		t.Fatalf("%+v", d)
	}
	var save, cancel *Button
	for i := range d.Buttons {
		switch d.Buttons[i].Title {
		case "保存":
			save = &d.Buttons[i]
		case "キャンセル":
			cancel = &d.Buttons[i]
		}
	}
	if save == nil || cancel == nil || !save.Default || save.Cancel || !cancel.Cancel || cancel.Default || !save.Enabled {
		t.Fatalf("%+v", d.Buttons)
	}

	windows, _, err := m.Dialogs(sys.pid)
	if err != nil || len(windows) != 1 {
		t.Fatalf("%v %v", windows, err)
	}
	pressed, err := Press(sys, Selector{Cancel: true}, 2*time.Second, Clock{Now: time.Now, Sleep: time.Sleep})
	if err != nil || !pressed.Closed || pressed.Button.Title != "キャンセル" {
		t.Errorf("%+v %v", pressed, err)
	}
	select {
	case err := <-done:
		if err != nil || !strings.Contains(stderr.String(), "cancelled -128") {
			t.Fatalf("osascript: %v %q %q", err, stdout.String(), stderr.String())
		}
	case <-time.After(15 * time.Second):
		t.Fatal("osascript did not return")
	}
	// 終了したプロセスの窓の問い合わせの結果を記録する（Vectorworks が押下の後に終了する場合の参考）。
	gone, err := m.Gone(windows[0])
	t.Logf("after the process exited: gone=%v err=%v", gone, err)
}
