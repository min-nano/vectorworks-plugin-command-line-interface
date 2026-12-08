package dialog

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeAX は擬似の axAPI。参照（axRef）ごとに文字列・配列・真偽値・要素（属性の表）のいずれかを保持する。
type fakeAX struct {
	loadErr    error
	notTrusted bool
	app        axRef
	next       axRef
	strs       map[axRef]string
	arrays     map[axRef][]axRef
	bools      map[axRef]bool
	attrs      map[axRef]map[string]axRef
	codes      map[axRef]map[string]int32
	names      map[axRef]string
	created    []string
	// cutStrings は文字列の書き込みを失敗させる。
	cutStrings  bool
	performCode int32
	performed   []axRef
	released    []axRef
	timeout     float32
	timeouts    map[axRef]float32
	pids        []int32
	paths       map[int32]string
}

func newFakeAX() *fakeAX {
	f := &fakeAX{
		next: 100, strs: map[axRef]string{}, arrays: map[axRef][]axRef{}, bools: map[axRef]bool{},
		attrs: map[axRef]map[string]axRef{}, codes: map[axRef]map[string]int32{}, names: map[axRef]string{},
		paths: map[int32]string{}, timeouts: map[axRef]float32{},
	}
	f.app = f.element(nil)
	return f
}

func (f *fakeAX) ref() axRef {
	f.next++
	return f.next
}

func (f *fakeAX) str(s string) axRef {
	r := f.ref()
	f.strs[r] = s
	return r
}

func (f *fakeAX) array(items ...axRef) axRef {
	r := f.ref()
	f.arrays[r] = items
	return r
}

func (f *fakeAX) boolean(b bool) axRef {
	r := f.ref()
	f.bools[r] = b
	return r
}

func (f *fakeAX) element(attrs map[string]axRef) axRef {
	r := f.ref()
	if attrs == nil {
		attrs = map[string]axRef{}
	}
	f.attrs[r] = attrs
	f.codes[r] = map[string]int32{}
	return r
}

// node は役割と子を持つ要素。
func (f *fakeAX) node(role string, attrs map[string]axRef, children ...axRef) axRef {
	if attrs == nil {
		attrs = map[string]axRef{}
	}
	attrs["AXRole"] = f.str(role)
	if children != nil {
		attrs["AXChildren"] = f.array(children...)
	}
	return f.element(attrs)
}

func (f *fakeAX) button(title string, enabled bool) axRef {
	return f.node("AXButton", map[string]axRef{"AXTitle": f.str(title), "AXEnabled": f.boolean(enabled)})
}

func (f *fakeAX) text(s string) axRef {
	return f.node("AXStaticText", map[string]axRef{"AXValue": f.str(s)})
}

func (f *fakeAX) load() error                   { return f.loadErr }
func (f *fakeAX) trusted() bool                 { return !f.notTrusted }
func (f *fakeAX) createApplication(int32) axRef { return f.app }
func (f *fakeAX) setTimeout(element axRef, seconds float32) {
	f.timeout = seconds
	f.timeouts[element] = seconds
}
func (f *fakeAX) createString(s string) axRef {
	f.created = append(f.created, s)
	r := f.ref()
	f.names[r] = s
	return r
}
func (f *fakeAX) copyAttribute(element, name axRef) (axRef, int32) {
	n := f.names[name]
	if code := f.codes[element][n]; code != 0 {
		return 0, code
	}
	v, ok := f.attrs[element][n]
	if !ok {
		return 0, axNoValue
	}
	return v, axSuccess
}
func (f *fakeAX) perform(element, _ axRef) int32 {
	f.performed = append(f.performed, element)
	return f.performCode
}
func (f *fakeAX) isString(ref axRef) bool { _, ok := f.strs[ref]; return ok }
func (f *fakeAX) isArray(ref axRef) bool  { _, ok := f.arrays[ref]; return ok }
func (f *fakeAX) isBoolean(ref axRef) bool {
	_, ok := f.bools[ref]
	return ok
}
func (f *fakeAX) stringSize(s axRef) int { return len(f.strs[s]) + 1 }
func (f *fakeAX) stringBytes(s axRef, buf []byte) bool {
	if f.cutStrings {
		return false
	}
	copy(buf, f.strs[s]+"\x00")
	return true
}
func (f *fakeAX) arrayCount(a axRef) int         { return len(f.arrays[a]) }
func (f *fakeAX) arrayItem(a axRef, i int) axRef { return f.arrays[a][i] }
func (f *fakeAX) booleanValue(b axRef) bool      { return f.bools[b] }
func (f *fakeAX) equal(a, b axRef) bool          { return a == b }
func (f *fakeAX) release(ref axRef)              { f.released = append(f.released, ref) }
func (f *fakeAX) listPids(buf []int32) int       { return copy(buf, f.pids) }
func (f *fakeAX) pidPath(pid int32, buf []byte) int {
	return copy(buf, f.paths[pid])
}

// macAlert は、保存（既定）とキャンセル（取りやめ）と無効なボタン、閉じるボタン、文言を持つモーダルの窓。
// 文言と保存のボタンはグループの中にある。
func macAlert(f *fakeAX, title string) (window, save, cancel axRef) {
	save = f.button("保存", true)
	cancel = f.button("キャンセル", true)
	f.attrs[cancel]["AXIdentifier"] = f.str("action-button-2")
	closeButton := f.button("", true)
	f.attrs[closeButton]["AXSubrole"] = f.str("AXCloseButton")
	group := f.node("AXGroup", nil, f.text("保存しますか?"), f.text("  "), save)
	window = f.node("AXWindow", map[string]axRef{
		"AXModal": f.boolean(true), "AXTitle": f.str(title),
		"AXDefaultButton": save, "AXCancelButton": cancel,
	}, group, cancel, f.button("有効化", false), closeButton)
	return window, save, cancel
}

// 窓は AXWindows の順（上から）に、モーダルでボタンを持つもののみを返す。押せるのは最上位のみ。
func TestMacReadsTheDialogs(t *testing.T) {
	f := newFakeAX()
	top, save, cancel := macAlert(f, "")
	below, _, _ := macAlert(f, "下")
	palette := f.node("AXWindow", map[string]axRef{"AXModal": f.boolean(false)}, f.button("OK", true))
	// AXModal が真偽値でない・ボタンが無い（進み具合）・子が配列でない・深すぎるボタンは対象としない。
	odd := f.node("AXWindow", map[string]axRef{"AXModal": f.str("yes")}, f.button("OK", true))
	progress := f.node("AXWindow", map[string]axRef{"AXModal": f.boolean(true)}, f.text("処理しています"))
	notArray := f.node("AXWindow", map[string]axRef{"AXModal": f.boolean(true), "AXChildren": f.str("x")})
	deep := f.button("深い", true)
	for range maxDepth + 1 {
		deep = f.node("AXGroup", nil, deep)
	}
	deepWindow := f.node("AXWindow", map[string]axRef{"AXModal": f.boolean(true)}, deep)
	f.attrs[f.app]["AXWindows"] = f.array(palette, top, odd, progress, notArray, deepWindow, below)

	m := newMac(f)
	windows, dialogs, err := m.Dialogs(1)
	if err != nil || len(windows) != 2 || len(dialogs) != 2 {
		t.Fatalf("%+v %v", dialogs, err)
	}
	if f.timeout != messagingTimeout || f.timeouts[top] != messagingTimeout || f.timeouts[save] != messagingTimeout {
		t.Fatal(f.timeouts)
	}
	want := Dialog{Title: "", Text: []string{"保存しますか?"}, Pressable: true, Buttons: []Button{
		{Title: "保存", Default: true, Enabled: true},
		{Title: "キャンセル", Identifier: "action-button-2", Cancel: true, Enabled: true},
		{Title: "有効化"},
	}}
	got := dialogs[0]
	if got.Title != want.Title || !slices.Equal(got.Text, want.Text) || got.Pressable != want.Pressable ||
		!slices.Equal(got.Buttons, want.Buttons) {
		t.Fatalf("%+v", got)
	}
	if dialogs[1].Title != "下" || dialogs[1].Pressable {
		t.Fatalf("%+v", dialogs[1])
	}
	if w := windows[0].(macWindow); w.window != top || !slices.Equal(w.buttons[:2], []axRef{save, cancel}) {
		t.Fatalf("%+v", w)
	}
	// 窓が無ければ空。
	f.attrs[f.app] = map[string]axRef{}
	if windows, dialogs, err := m.Dialogs(1); err != nil || windows != nil || dialogs != nil {
		t.Fatalf("%v %v %v", windows, dialogs, err)
	}
	// 属性の名前は 1 度のみ作成する。
	for _, name := range f.created {
		if strings.Count(strings.Join(f.created, "\n")+"\n", name+"\n") != 1 {
			t.Fatalf("%q is created twice: %q", name, f.created)
		}
	}
}

// 文字列を書き込めない・文字列でない値は空の文字列とする。
func TestMacReadsAStringThatIsNotAString(t *testing.T) {
	f := newFakeAX()
	window, _, _ := macAlert(f, "題")
	f.attrs[f.app]["AXWindows"] = f.array(window)
	f.cutStrings = true
	_, dialogs, err := newMac(f).Dialogs(1)
	if err != nil || len(dialogs) != 0 {
		t.Fatalf("%+v %v", dialogs, err)
	}
	f.cutStrings = false
	f.attrs[window]["AXTitle"] = f.boolean(true)
	_, dialogs, err = newMac(f).Dialogs(1)
	if err != nil || len(dialogs) != 1 || dialogs[0].Title != "" {
		t.Fatalf("%+v %v", dialogs, err)
	}
}

// 読み取りのいずれかの段階で応答が無ければ ErrBusy、許可が無ければ ErrNotPermitted、その他の AX の失敗は
// その番号を含む失敗とする。
func TestMacReportsTheAXErrors(t *testing.T) {
	type at struct {
		element func(f *fakeAX, window, save axRef) axRef
		attr    string
	}
	app := func(f *fakeAX, _, _ axRef) axRef { return f.app }
	window := func(_ *fakeAX, w, _ axRef) axRef { return w }
	save := func(_ *fakeAX, _, b axRef) axRef { return b }
	group := func(f *fakeAX, w, _ axRef) axRef { return f.arrays[f.attrs[w]["AXChildren"]][0] }
	text := func(f *fakeAX, w, b axRef) axRef { return f.arrays[f.attrs[group(f, w, b)]["AXChildren"]][0] }
	for _, c := range []at{
		{app, "AXWindows"}, {window, "AXModal"}, {window, "AXChildren"}, {window, "AXTitle"},
		{window, "AXDefaultButton"}, {window, "AXCancelButton"}, {group, "AXChildren"}, {group, "AXRole"},
		{text, "AXValue"}, {save, "AXSubrole"}, {save, "AXTitle"}, {save, "AXIdentifier"}, {save, "AXEnabled"},
	} {
		for code, want := range map[int32]error{axCannotComplete: ErrBusy, axAPIDisabled: ErrNotPermitted, -25200: nil} {
			f := newFakeAX()
			w, b, _ := macAlert(f, "")
			f.attrs[f.app]["AXWindows"] = f.array(w)
			f.codes[c.element(f, w, b)][c.attr] = code
			_, _, err := newMac(f).Dialogs(1)
			if want != nil && !errors.Is(err, want) || want == nil && (err == nil || !strings.Contains(err.Error(), "-25200")) {
				t.Errorf("%s (%d): %v", c.attr, code, err)
			}
		}
	}
	// 属性が無い・対応しないことは失敗としない。
	f := newFakeAX()
	w, _, _ := macAlert(f, "題")
	f.attrs[f.app]["AXWindows"] = f.array(w)
	f.codes[w]["AXTitle"] = axAttrUnsupported
	if _, dialogs, err := newMac(f).Dialogs(1); err != nil || len(dialogs) != 1 || dialogs[0].Title != "" {
		t.Fatalf("%+v %v", dialogs, err)
	}
}

// 読み込めない・許可が無い・要素を作成できなければ、読み取らない。
func TestMacRefusesToRead(t *testing.T) {
	f := newFakeAX()
	f.loadErr = errors.New("no library")
	if _, _, err := newMac(f).Dialogs(1); !errors.Is(err, f.loadErr) {
		t.Fatal(err)
	}
	f = newFakeAX()
	f.notTrusted = true
	if _, _, err := newMac(f).Dialogs(1); !errors.Is(err, ErrNotPermitted) {
		t.Fatal(err)
	}
	f = newFakeAX()
	f.app = 0
	if _, _, err := newMac(f).Dialogs(1); err == nil {
		t.Fatal()
	}
}

// Vectorworks のプロセスは実行ファイルのパスで探索する。プロセスが多ければ領域を広げて読み直す。
func TestMacFindsVectorworks(t *testing.T) {
	app := "/Applications/Vectorworks 2026/Vectorworks 2026.app/Contents/MacOS/Vectorworks 2026"
	f := newFakeAX()
	for pid := range int32(3000) {
		f.pids = append(f.pids, pid)
		f.paths[pid] = "/usr/bin/other"
	}
	delete(f.paths, 5)
	f.pids = append(f.pids, -1)
	f.paths[2999] = app
	m := newMac(f)
	m.app = "/Vectorworks 2026.app/Contents/MacOS/"
	if pid, err := m.Find(); err != nil || pid != 2999 {
		t.Fatalf("%d %v", pid, err)
	}
	f.paths[7] = app
	if _, err := m.Find(); err == nil || !strings.Contains(err.Error(), "2 processes") {
		t.Fatal(err)
	}
	delete(f.paths, 7)
	delete(f.paths, 2999)
	if _, err := m.Find(); !errors.Is(err, ErrNotRunning) {
		t.Fatal(err)
	}
	f.pids = nil
	if _, err := m.Find(); err == nil || errors.Is(err, ErrNotRunning) {
		t.Fatal(err)
	}
	f.loadErr = errors.New("no library")
	if _, err := m.Find(); !errors.Is(err, f.loadErr) {
		t.Fatal(err)
	}
}

// 押下は AXPress。応答が無いことは押したものとし、その他の失敗は返す。閉じたかは AXRole で確認する。
func TestMacPressesAndChecksTheWindow(t *testing.T) {
	f := newFakeAX()
	w, save, cancel := macAlert(f, "")
	m := newMac(f)
	target := macWindow{window: w, buttons: []axRef{save, cancel}}
	if err := m.CanPress(1); err != nil {
		t.Fatal(err)
	}
	if err := m.Press(target, 1); err != nil || !slices.Equal(f.performed, []axRef{cancel}) {
		t.Fatalf("%v %v", f.performed, err)
	}
	f.performCode = axCannotComplete
	if err := m.Press(target, 0); err != nil {
		t.Fatal(err)
	}
	f.performCode = axAPIDisabled
	if err := m.Press(target, 0); !errors.Is(err, ErrNotPermitted) {
		t.Fatal(err)
	}
	for code, want := range map[int32]bool{axSuccess: false, axInvalidUIElement: true} {
		f.codes[w]["AXRole"] = code
		if gone, err := m.Gone(target); err != nil || gone != want {
			t.Fatalf("%d: %v %v", code, gone, err)
		}
	}
	f.codes[w]["AXRole"] = axCannotComplete
	if _, err := m.Gone(target); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}

	// Press の手順から、最上位のダイアログの既定のボタンを押し、閉じたことを確認する。
	f.attrs[f.app]["AXWindows"] = f.array(w)
	f.performCode = axSuccess
	f.codes[w]["AXRole"] = axInvalidUIElement
	pressed, err := Press(found{m}, Selector{Default: true}, time.Second, stepClock())
	if err != nil || !pressed.Closed || pressed.Button.Title != "保存" || f.performed[len(f.performed)-1] != save {
		t.Fatalf("%+v %v", pressed, err)
	}
}

// found は Find のみを差し替えた System。
type found struct{ *macSystem }

func (found) Find() (int, error) { return 1, nil }
