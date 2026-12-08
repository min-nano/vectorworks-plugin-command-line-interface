package dialog

import (
	"errors"
	"testing"
	"time"
)

// fake は擬似の System。ダイアログを上から順に保持し、押した回数と閉じるまでの確認の回数を記録する。
type fake struct {
	pid       int
	findErr   error
	dialogs   []Dialog
	readErr   error
	pressErr  error
	canErr    error
	pressed   []int
	goneAfter int
	goneErr   error
	checks    int
	// findAfterPress は押した後の Find の結果（nil ならば押す前と同じ）。
	findAfterPress *struct {
		pid int
		err error
	}
}

func (f *fake) Find() (int, error) {
	if f.findAfterPress != nil && len(f.pressed) > 0 {
		return f.findAfterPress.pid, f.findAfterPress.err
	}
	return f.pid, f.findErr
}
func (f *fake) Dialogs(int) ([]Window, []Dialog, error) {
	if f.readErr != nil {
		return nil, nil, f.readErr
	}
	windows := make([]Window, len(f.dialogs))
	for i := range windows {
		windows[i] = i
	}
	return windows, f.dialogs, nil
}
func (f *fake) CanPress(int) error { return f.canErr }
func (f *fake) Press(window Window, button int) error {
	if window.(int) != 0 {
		panic("pressed a dialog below the topmost")
	}
	f.pressed = append(f.pressed, button)
	return f.pressErr
}
func (f *fake) Gone(Window) (bool, error) {
	f.checks++
	if f.goneErr != nil {
		return false, f.goneErr
	}
	return f.goneAfter >= 0 && f.checks > f.goneAfter, nil
}

// stepClock は Sleep の度に時刻を進める。
func stepClock() Clock {
	now := time.Unix(0, 0)
	return Clock{Now: func() time.Time { return now }, Sleep: func(d time.Duration) { now = now.Add(d) }}
}

func id(n int) *int { return &n }

// alert は OK（既定）とキャンセルの 2 つのボタンのダイアログ。
func alert() Dialog {
	return Dialog{Title: "", Text: []string{"保存しますか?"}, Pressable: true, Buttons: []Button{
		{Title: "保存", ID: id(1), Default: true, Enabled: true},
		{Title: "キャンセル", ID: id(2), Cancel: true, Enabled: true},
		{Title: "有効化", ID: id(7), Enabled: false},
	}}
}

func TestReadListsTheDialogs(t *testing.T) {
	f := &fake{pid: 42, dialogs: []Dialog{alert()}}
	list, err := Read(f)
	if err != nil || list.PID != 42 || len(list.Dialogs) != 1 {
		t.Fatalf("%+v %v", list, err)
	}
	// ダイアログが無ければ空の配列（null にしない）。
	list, err = Read(&fake{pid: 42})
	if err != nil || list.Dialogs == nil || len(list.Dialogs) != 0 {
		t.Fatalf("%+v %v", list, err)
	}
	if _, err := Read(&fake{findErr: ErrNotRunning}); !errors.Is(err, ErrNotRunning) {
		t.Fatal(err)
	}
	if _, err := Read(&fake{readErr: ErrBusy}); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
}

func TestPressSelectsTheButton(t *testing.T) {
	for _, c := range []struct {
		sel  Selector
		want int
	}{
		{Selector{Default: true}, 0},
		{Selector{Cancel: true}, 1},
		{Selector{Title: "キャンセル"}, 1},
		{Selector{ID: id(1)}, 0},
	} {
		f := &fake{pid: 1, dialogs: []Dialog{alert()}}
		got, err := Press(f, c.sel, time.Second, stepClock())
		if err != nil || !got.Closed || len(f.pressed) != 1 || f.pressed[0] != c.want ||
			got.Button.Title != alert().Buttons[c.want].Title {
			t.Fatalf("%+v: %+v %v %v", c.sel, got, err, f.pressed)
		}
	}
}

// 押す前の失敗では何も押さない。
func TestPressRefusesWithoutPressing(t *testing.T) {
	below := alert()
	below.Pressable = false
	two := alert()
	two.Buttons = append(two.Buttons, Button{Title: "保存", Enabled: true})
	for _, c := range []struct {
		name string
		f    *fake
		sel  Selector
		want error
	}{
		{"no dialog", &fake{}, Selector{Default: true}, ErrNoDialog},
		{"topmost not pressable", &fake{dialogs: []Dialog{below, alert()}}, Selector{Default: true}, ErrNoDialog},
		{"no button", &fake{dialogs: []Dialog{alert()}}, Selector{Title: "OK"}, ErrNoButton},
		{"two buttons", &fake{dialogs: []Dialog{two}}, Selector{Title: "保存"}, ErrNoButton},
		{"disabled", &fake{dialogs: []Dialog{alert()}}, Selector{Title: "有効化"}, ErrDisabled},
		{"not permitted", &fake{dialogs: []Dialog{alert()}, canErr: ErrNotPermitted}, Selector{Default: true}, ErrNotPermitted},
		{"not running", &fake{findErr: ErrNotRunning}, Selector{Default: true}, ErrNotRunning},
		{"busy", &fake{readErr: ErrBusy}, Selector{Default: true}, ErrBusy},
	} {
		_, err := Press(c.f, c.sel, time.Second, stepClock())
		if !errors.Is(err, c.want) || len(c.f.pressed) != 0 {
			t.Errorf("%s: %v %v", c.name, err, c.f.pressed)
		}
	}
}

// 押した後は、閉じるまで確認を続け（応答が無い間も）、期限を過ぎたら閉じていないとして返す。
func TestPressWaitsForTheDialogToClose(t *testing.T) {
	f := &fake{dialogs: []Dialog{alert()}, goneAfter: 5}
	got, err := Press(f, Selector{Default: true}, time.Second, stepClock())
	if err != nil || !got.Closed || f.checks != 6 {
		t.Fatalf("%+v %v %d", got, err, f.checks)
	}
	f = &fake{dialogs: []Dialog{alert()}, goneErr: ErrBusy}
	got, err = Press(f, Selector{Default: true}, time.Second, stepClock())
	if err != nil || got.Closed || f.checks < 10 || len(f.pressed) != 1 {
		t.Fatalf("%+v %v %d", got, err, f.checks)
	}
	f = &fake{dialogs: []Dialog{alert()}, goneAfter: -1}
	got, err = Press(f, Selector{Default: true}, 0, stepClock())
	if err != nil || got.Closed || f.checks != 1 {
		t.Fatalf("%+v %v %d", got, err, f.checks)
	}
}

func TestSelectorValid(t *testing.T) {
	if !(Selector{Default: true}).Valid() || (Selector{}).Valid() || (Selector{Default: true, Cancel: true}).Valid() {
		t.Fatal()
	}
}

// 押下の失敗は返す。押した後の確認が応答の無いこと以外で失敗すれば、閉じたかは不明として返す。
func TestPressReportsTheFailuresAfterSelecting(t *testing.T) {
	f := &fake{dialogs: []Dialog{alert()}, pressErr: ErrNotPermitted}
	got, err := Press(f, Selector{Default: true}, time.Second, stepClock())
	if !errors.Is(err, ErrNotPermitted) || got.Closed || got.Button.Title != "保存" {
		t.Fatalf("%+v %v", got, err)
	}
	f = &fake{pid: 7, dialogs: []Dialog{alert()}, goneErr: errors.New("read AXRole")}
	got, err = Press(f, Selector{Default: true}, time.Second, stepClock())
	if err != nil || got.Closed || got.Unchecked != "read AXRole" || f.checks != 1 {
		t.Fatalf("%+v %v %d", got, err, f.checks)
	}
}

// 確認が失敗しても、Vectorworks が終了していれば（別のプロセスになっていれば）閉じたものとする。
func TestPressCountsAQuitAsClosed(t *testing.T) {
	for _, after := range []struct {
		pid int
		err error
	}{{0, ErrNotRunning}, {8, nil}} {
		// 応答が無いこと（mac は終了したプロセスへの問い合わせが ErrBusy になる）も同様。
		for _, goneErr := range []error{errors.New("read AXRole"), ErrBusy} {
			f := &fake{pid: 7, dialogs: []Dialog{alert()}, goneErr: goneErr}
			f.findAfterPress = &after
			got, err := Press(f, Selector{Default: true}, time.Second, stepClock())
			if err != nil || !got.Closed || got.Unchecked != "" || f.checks != 1 {
				t.Fatalf("%+v %v %d", got, err, f.checks)
			}
		}
	}
}

// 指定の無い Selector では何も押さない。
func TestPressRefusesAnEmptySelector(t *testing.T) {
	f := &fake{dialogs: []Dialog{alert()}}
	if _, err := Press(f, Selector{}, time.Second, stepClock()); !errors.Is(err, ErrNoButton) || len(f.pressed) != 0 {
		t.Fatal(err)
	}
}
