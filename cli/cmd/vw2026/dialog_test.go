package main

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/dialog"
)

// noVectorworks は Vectorworks が動いていない System（invoke の既定）。
type noVectorworks struct{}

func (noVectorworks) Find() (int, error) { return 0, dialog.ErrNotRunning }
func (noVectorworks) Dialogs(int) ([]dialog.Window, []dialog.Dialog, error) {
	return nil, nil, dialog.ErrNotRunning
}
func (noVectorworks) CanPress(int) error               { return dialog.ErrNotRunning }
func (noVectorworks) Press(dialog.Window, int) error   { return dialog.ErrNotRunning }
func (noVectorworks) Gone(dialog.Window) (bool, error) { return false, dialog.ErrNotRunning }

// fakeDialogs は 1 枚のダイアログを表示している Vectorworks。
type fakeDialogs struct {
	dialogs []dialog.Dialog
	readErr error
	canErr  error
	closes  bool
	goneErr error
	pressed []int
}

func (f *fakeDialogs) Find() (int, error) { return 42, nil }
func (f *fakeDialogs) Dialogs(int) ([]dialog.Window, []dialog.Dialog, error) {
	windows := make([]dialog.Window, len(f.dialogs))
	return windows, f.dialogs, f.readErr
}
func (f *fakeDialogs) CanPress(int) error { return f.canErr }
func (f *fakeDialogs) Press(_ dialog.Window, button int) error {
	f.pressed = append(f.pressed, button)
	return nil
}
func (f *fakeDialogs) Gone(dialog.Window) (bool, error) { return f.closes, f.goneErr }

func stepClock() dialog.Clock {
	now := time.Unix(0, 0)
	return dialog.Clock{Now: func() time.Time { return now }, Sleep: func(d time.Duration) { now = now.Add(d) }}
}

func warning() *fakeDialogs {
	return &fakeDialogs{closes: true, dialogs: []dialog.Dialog{{
		Title: "", Text: []string{"バックアップフォルダを作成することができませんでした"}, Pressable: true,
		Buttons: []dialog.Button{
			{Title: "OK", Default: true, Enabled: true},
			{Title: "有効化", Enabled: false},
		},
	}}}
}

func TestDialogList(t *testing.T) {
	r := invoke(t, opts{dialogs: warning()}, "dialog", "list")
	if r.code != exitOK || !strings.HasPrefix(r.stdout, `{"pid":42,"dialogs":[{"title":"","text":["バックアップ`) ||
		!strings.Contains(r.stdout, `{"title":"OK","default":true,"cancel":false,"enabled":true}`) {
		t.Fatalf("%+v", r)
	}
	r = invoke(t, opts{dialogs: &fakeDialogs{}}, "dialog", "list")
	if r.code != exitOK || r.stdout != `{"pid":42,"dialogs":[]}`+"\n" {
		t.Fatalf("%+v", r)
	}
}

func TestDialogPress(t *testing.T) {
	f := warning()
	r := invoke(t, opts{dialogs: f}, "dialog", "press", "default")
	if r.code != exitOK || !strings.Contains(r.stdout, `"button":{"title":"OK"`) ||
		!strings.HasSuffix(r.stdout, `"closed":true}`+"\n") || len(f.pressed) != 1 {
		t.Fatalf("%+v", r)
	}
	f = warning()
	r = invoke(t, opts{dialogs: f}, "dialog", "press", "title=OK")
	if r.code != exitOK || len(f.pressed) != 1 {
		t.Fatalf("%+v", r)
	}
	// 押したが閉じなければ 4（押したことは出力する）。
	f = warning()
	f.closes = false
	r = invoke(t, opts{dialogs: f}, "dialog", "press", "default")
	if r.code != exitNoResponse || !strings.Contains(r.stdout, `"closed":false`) || len(f.pressed) != 1 {
		t.Fatalf("%+v", r)
	}
	// 閉じたかを確認できなければ、その理由を出力して 4。
	f = warning()
	f.closes = false
	f.goneErr = errors.New("read AXRole: AX error -25200")
	r = invoke(t, opts{dialogs: f}, "dialog", "press", "default")
	if r.code != exitNoResponse || !strings.Contains(r.stdout, `"unchecked":"read AXRole: AX error -25200"`) ||
		!strings.Contains(r.stderr, "could not check") {
		t.Fatalf("%+v", r)
	}
}

// 何も押さない失敗の終了コード。
func TestDialogFailures(t *testing.T) {
	notPermitted := warning()
	notPermitted.canErr = dialog.ErrNotPermitted
	for _, c := range []struct {
		name    string
		dialogs dialog.System
		args    []string
		code    int
	}{
		{"not running", noVectorworks{}, []string{"dialog", "list"}, exitDown},
		{"not running press", noVectorworks{}, []string{"dialog", "press", "default"}, exitDown},
		{"busy", &fakeDialogs{readErr: dialog.ErrBusy}, []string{"dialog", "list"}, exitTimeout},
		{"no permission", &fakeDialogs{readErr: dialog.ErrNotPermitted}, []string{"dialog", "list"}, exitNotPermitted},
		{"cannot press", notPermitted, []string{"dialog", "press", "default"}, exitNotPermitted},
		{"no dialog", &fakeDialogs{}, []string{"dialog", "press", "default"}, exitNothingToPress},
		{"disabled", warning(), []string{"dialog", "press", "title=有効化"}, exitNothingToPress},
		{"no button", warning(), []string{"dialog", "press", "cancel"}, exitUsage},
		{"bad selector", warning(), []string{"dialog", "press", "OK"}, exitUsage},
		{"empty title", warning(), []string{"dialog", "press", "title="}, exitUsage},
		{"bad id", warning(), []string{"dialog", "press", "id=x"}, exitUsage},
		{"other failure", &fakeDialogs{readErr: errors.New("read AXWindows: AX error -25200")}, []string{"dialog", "list"}, exitFailure},
	} {
		r := invoke(t, opts{dialogs: c.dialogs}, c.args...)
		if r.code != c.code || r.stdout != "" || r.stderr == "" {
			t.Errorf("%s: %+v", c.name, r)
		}
		if f, ok := c.dialogs.(*fakeDialogs); ok && len(f.pressed) != 0 {
			t.Errorf("%s: pressed %v", c.name, f.pressed)
		}
	}
}

// 擬似の System と時刻を渡さなければ、OS の System と実際の時刻を使用する。
func TestDialogDefaults(t *testing.T) {
	e := &env{}
	if dialogSystem(e) == nil {
		t.Fatal("no system")
	}
	clock := e.clock()
	before := time.Now()
	clock.Sleep(time.Millisecond)
	if clock.Now().Before(before) {
		t.Fatal("the clock does not run")
	}
}
