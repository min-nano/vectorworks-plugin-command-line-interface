package dialog

import (
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// self は自身のプロセスのダイアログを扱う System（Vectorworks の代わりに、テストが MessageBox で表示した
// ダイアログを読み、押す）。
type self struct{ *winSystem }

func (self) Find() (int, error) { return os.Getpid(), nil }

// 実際の #32770 のダイアログ（MessageBox）を、文言とボタンを読み取り、cancel で押して閉じる。押した
// ボタンが MessageBox の戻り値になることで、本物の押下であることを確認する。
func TestWindowsReadsAndPressesAMessageBox(t *testing.T) {
	const mbOKCancel = 0x1
	messageBox := user32.NewProc("MessageBoxW")
	text, _ := syscall.UTF16PtrFromString("図面を保存しますか?")
	title, _ := syscall.UTF16PtrFromString("Vectorworks")
	returned := make(chan uintptr, 1)
	go func() {
		runtime.LockOSThread()
		r, _, _ := messageBox.Call(0, uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(title)), mbOKCancel)
		returned <- r
	}()
	sys := self{newWindows(winLib{})}

	var list List
	for deadline := time.Now().Add(10 * time.Second); ; {
		var err error
		list, err = Read(sys)
		if err != nil {
			t.Fatal(err)
		}
		if len(list.Dialogs) > 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(list.Dialogs) != 1 {
		t.Fatalf("dialogs: %+v", list)
	}
	d := list.Dialogs[0]
	if d.Title != "Vectorworks" || !d.Pressable || len(d.Text) != 1 || d.Text[0] != "図面を保存しますか?" {
		t.Fatalf("%+v", d)
	}
	var ok, cancel *Button
	for i := range d.Buttons {
		switch *d.Buttons[i].ID {
		case 1:
			ok = &d.Buttons[i]
		case 2:
			cancel = &d.Buttons[i]
		}
	}
	if ok == nil || cancel == nil || !ok.Default || ok.Cancel || !cancel.Cancel || cancel.Default || !ok.Enabled {
		t.Fatalf("%+v", d.Buttons)
	}

	pressed, err := Press(sys, Selector{Cancel: true}, 10*time.Second, Clock{Now: time.Now, Sleep: time.Sleep})
	if err != nil || !pressed.Closed || pressed.Button.Title != cancel.Title {
		t.Fatalf("%+v %v", pressed, err)
	}
	select {
	case r := <-returned:
		if r != 2 {
			t.Fatalf("MessageBox returned %d, want IDCANCEL", r)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the message box did not return")
	}
	if list, err := Read(sys); err != nil || len(list.Dialogs) != 0 {
		t.Fatalf("%+v %v", list, err)
	}
}

// 同じ整合性レベルのプロセス（自身）のダイアログは押せる。
func TestWindowsCanPressItsOwnProcess(t *testing.T) {
	if err := New().CanPress(os.Getpid()); err != nil {
		t.Fatal(err)
	}
}

// Vectorworks が動いていなければ ErrNotRunning（CI の計算機には Vectorworks が無い）。
func TestWindowsFindsNoVectorworks(t *testing.T) {
	if _, err := New().Find(); err != ErrNotRunning {
		t.Fatal(err)
	}
}

// 実行ファイルの名前でプロセスを探索する（自身のテストの実行ファイルを Vectorworks の代わりとする）。
func TestWindowsFindsTheProcessByName(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	w := newWindows(winLib{})
	w.exe = filepath.Base(executable)
	if pid, err := w.Find(); err != nil || pid != os.Getpid() {
		t.Fatalf("%d %v", pid, err)
	}
}
