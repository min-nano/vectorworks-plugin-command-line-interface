package dialog

import (
	"encoding/binary"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
	"unsafe"
)

// fakeWin は擬似の win32API。窓ごとにクラス・文字・状態を保持する。
type fakeWin struct {
	snapErr  error
	procs    []winProcess
	at       int
	closed   []uintptr
	tops     []hwnd
	kids     map[hwnd][]hwnd
	owners   map[hwnd]int
	classes  map[hwnd]string
	hidden   map[hwnd]bool
	disabled map[hwnd]bool
	gone     map[hwnd]bool
	parents  map[hwnd]hwnd
	ids      map[hwnd]int
	texts    map[hwnd]string
	// busy の窓は応答しない。textBusy の窓は WM_GETTEXT のみ応答しない。
	busy     map[hwnd]bool
	textBusy map[hwnd]bool
	defIDs   map[hwnd]uintptr
	// defBusy の窓は DM_GETDEFID のみ応答しない。
	defBusy map[hwnd]bool
	clicked []hwnd
	next    hwnd
	// levels はプロセスのハンドルごとの整合性レベル（currentProcess は 1）。
	levels   map[uintptr]uint32
	openErr  error
	tokenErr map[uintptr]error
	zeroSize bool
	labelErr error
}

func newFakeWin() *fakeWin {
	return &fakeWin{
		kids: map[hwnd][]hwnd{}, owners: map[hwnd]int{}, classes: map[hwnd]string{}, hidden: map[hwnd]bool{},
		disabled: map[hwnd]bool{}, gone: map[hwnd]bool{}, parents: map[hwnd]hwnd{}, ids: map[hwnd]int{},
		texts: map[hwnd]string{}, busy: map[hwnd]bool{}, textBusy: map[hwnd]bool{}, defIDs: map[hwnd]uintptr{},
		defBusy: map[hwnd]bool{},
		next:    1000, levels: map[uintptr]uint32{1: 0x2000}, tokenErr: map[uintptr]error{},
	}
}

func (f *fakeWin) window(class, text string) hwnd {
	f.next++
	f.classes[f.next] = class
	f.texts[f.next] = text
	return f.next
}

// top は pid の最上位窓を末尾（下）に加える。
func (f *fakeWin) top(pid int, class, text string) hwnd {
	w := f.window(class, text)
	f.owners[w] = pid
	f.tops = append(f.tops, w)
	return w
}

// child は parent の子窓を加え、子孫として列挙されるように祖先にも加える。
func (f *fakeWin) child(parent hwnd, class, text string, id int) hwnd {
	w := f.window(class, text)
	f.parents[w] = parent
	f.ids[w] = id
	for p := parent; p != 0; p = f.parents[p] {
		f.kids[p] = append(f.kids[p], w)
	}
	return w
}

func (f *fakeWin) snapshot() (uintptr, error) { return 77, f.snapErr }
func (f *fakeWin) process(_ uintptr, first bool) (winProcess, error) {
	if first {
		f.at = 0
	}
	if f.at >= len(f.procs) {
		return winProcess{}, errors.New("no more files")
	}
	f.at++
	return f.procs[f.at-1], nil
}
func (f *fakeWin) closeHandle(h uintptr)   { f.closed = append(f.closed, h) }
func (f *fakeWin) windows() []hwnd         { return f.tops }
func (f *fakeWin) children(w hwnd) []hwnd  { return f.kids[w] }
func (f *fakeWin) owner(w hwnd) int        { return f.owners[w] }
func (f *fakeWin) className(w hwnd) string { return f.classes[w] }
func (f *fakeWin) visible(w hwnd) bool     { return !f.hidden[w] }
func (f *fakeWin) enabled(w hwnd) bool     { return !f.disabled[w] }
func (f *fakeWin) exists(w hwnd) bool      { return !f.gone[w] }
func (f *fakeWin) parent(w hwnd) hwnd      { return f.parents[w] }
func (f *fakeWin) controlID(w hwnd) int    { return f.ids[w] }
func (f *fakeWin) currentProcess() uintptr { return 1 }
func (f *fakeWin) integritySize(uintptr) uint32 {
	return map[bool]uint32{false: 32, true: 0}[f.zeroSize]
}
func (f *fakeWin) send(w hwnd, msg uint32, _, _ uintptr, timeoutMs uint32) (uintptr, bool) {
	if f.busy[w] || timeoutMs == 0 {
		return 0, false
	}
	switch msg {
	case wmGetTextLength:
		return uintptr(len(utf16.Encode([]rune(f.texts[w])))), true
	case dmGetDefID:
		return f.defIDs[w], !f.defBusy[w]
	case bmClick:
		f.clicked = append(f.clicked, w)
	}
	return 0, true
}
func (f *fakeWin) getText(w hwnd, buf []uint16, _ uint32) (int, bool) {
	if f.busy[w] || f.textBusy[w] {
		return 0, false
	}
	return copy(buf, utf16.Encode([]rune(f.texts[w]))), true
}
func (f *fakeWin) openProcess(pid int) (uintptr, error) { return uintptr(pid), f.openErr }
func (f *fakeWin) openToken(process uintptr) (uintptr, error) {
	return process + 5000, f.tokenErr[process]
}

// integrityLabel は TOKEN_MANDATORY_LABEL を書き込む（SID はバッファの 16 バイト目から）。
func (f *fakeWin) integrityLabel(token uintptr, buf []byte) error {
	if f.labelErr != nil {
		return f.labelErr
	}
	label(buf, 16, 1, f.levels[token-5000])
	return nil
}

// label は buf に、at バイト目の SID（副権限 count 個の最後が level）を指す TOKEN_MANDATORY_LABEL を書き込む。
func label(buf []byte, at uintptr, count byte, level uint32) {
	*(*uintptr)(unsafe.Pointer(&buf[0])) = uintptr(unsafe.Pointer(&buf[0])) + at
	buf[at] = 1
	buf[at+1] = count
	if count > 0 {
		binary.LittleEndian.PutUint32(buf[at+8+uintptr(count-1)*4:], level)
	}
}

// winAlert は pid の保存（既定）・キャンセル・無効なボタンと文言を持つ #32770 を加える。
func winAlert(f *fakeWin, pid int, title string) (top, save, cancel hwnd) {
	top = f.top(pid, "#32770", title)
	f.child(top, "Static", "保存しますか?\r\n", 0xFFFF)
	f.child(top, "Static", "  ", 0xFFFF)
	f.hidden[f.child(top, "Static", "見えない", 0xFFFF)] = true
	save = f.child(top, "Button", "保存", 1)
	cancel = f.child(top, "Button", "キャンセル", 2)
	f.disabled[f.child(top, "Button", "有効化", 7)] = true
	f.hidden[f.child(top, "Button", "見えない", 8)] = true
	// 直下でないボタンは対象としない。
	group := f.child(top, "Static", "", 0xFFFF)
	f.child(group, "Button", "孫", 9)
	f.defIDs[top] = dcHasDefID<<16 | 1
	return top, save, cancel
}

// 窓は上から順に、pid の可視の #32770 で可視のボタンを直下に持つもののみを返す。押せるのは最上位で
// 有効なもののみ。
func TestWindowsReadsTheDialogs(t *testing.T) {
	f := newFakeWin()
	winAlert(f, 7, "他のプロセス")
	f.top(42, "Vectorworks", "図面")
	f.hidden[f.top(42, "#32770", "見えない")] = true
	progress := f.top(42, "#32770", "進み具合")
	f.hidden[f.child(progress, "Button", "中止", 2)] = true
	top, save, cancel := winAlert(f, 42, "Vectorworks")
	below, _, _ := winAlert(f, 42, "下")
	f.disabled[below] = true
	// 既定のボタンを返さない（DM_GETDEFID が DC_HASDEFID を持たない）窓には既定が無い。
	plain, _, _ := winAlert(f, 42, "既定なし")
	f.defIDs[plain] = 1
	f.disabled[plain] = true

	w := newWindows(f)
	windows, dialogs, err := w.Dialogs(42)
	if err != nil || len(windows) != 3 || len(dialogs) != 3 {
		t.Fatalf("%+v %v", dialogs, err)
	}
	want := Dialog{Title: "Vectorworks", Text: []string{"保存しますか?"}, Pressable: true, Buttons: []Button{
		{Title: "保存", ID: id(1), Default: true, Enabled: true},
		{Title: "キャンセル", ID: id(2), Cancel: true, Enabled: true},
		{Title: "有効化", ID: id(7)},
	}}
	got := dialogs[0]
	if got.Title != want.Title || !slices.Equal(got.Text, want.Text) || !got.Pressable || len(got.Buttons) != 3 {
		t.Fatalf("%+v", got)
	}
	for i, b := range got.Buttons {
		if b.Title != want.Buttons[i].Title || *b.ID != *want.Buttons[i].ID || b.Default != want.Buttons[i].Default ||
			b.Cancel != want.Buttons[i].Cancel || b.Enabled != want.Buttons[i].Enabled {
			t.Fatalf("%d: %+v", i, b)
		}
	}
	if dialogs[1].Title != "下" || dialogs[1].Pressable || dialogs[2].Buttons[0].Default {
		t.Fatalf("%+v", dialogs[1:])
	}
	if target := windows[0].(pressTarget); target.window != top || !slices.Equal(target.buttons[:2], []hwnd{save, cancel}) {
		t.Fatalf("%+v", target)
	}
	f.busy[plain] = false
	f.defIDs[top] = 0
	if _, dialogs, err := w.Dialogs(42); err != nil || dialogs[0].Buttons[0].Default {
		t.Fatalf("%+v %v", dialogs, err)
	}
}

// 題・既定のボタン・文言・ボタンの文字を読めなければ（応答が無ければ）ErrBusy（既定のボタンが無い
// ものとすると、default の指定が誤りであるかのように拒否されるため）。
func TestWindowsReportsAWindowThatDoesNotAnswer(t *testing.T) {
	for _, c := range []struct {
		name string
		set  func(f *fakeWin, top, save hwnd)
	}{
		{"title", func(f *fakeWin, top, _ hwnd) { f.busy[top] = true }},
		{"title text", func(f *fakeWin, top, _ hwnd) { f.textBusy[top] = true }},
		{"static", func(f *fakeWin, top, _ hwnd) { f.busy[f.kids[top][0]] = true }},
		{"button", func(f *fakeWin, _, save hwnd) { f.textBusy[save] = true }},
		{"default", func(f *fakeWin, top, _ hwnd) { f.defBusy[top] = true }},
	} {
		f := newFakeWin()
		top, save, _ := winAlert(f, 42, "")
		c.set(f, top, save)
		if _, _, err := newWindows(f).Dialogs(42); !errors.Is(err, ErrBusy) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

// Vectorworks の本体は、名前が一致し、親が同じ名前でないプロセス（名前は大文字と小文字を区別しない）。
func TestWindowsFindsVectorworks(t *testing.T) {
	f := newFakeWin()
	w := newWindows(f)
	exe := w.exe
	f.procs = []winProcess{
		{pid: 4, parent: 0, name: "System"},
		{pid: 10, parent: 4, name: "explorer.exe"},
		{pid: 20, parent: 10, name: strings.ToUpper(exe)},
		{pid: 21, parent: 20, name: exe},
		{pid: 22, parent: 20, name: exe},
	}
	if pid, err := w.Find(); err != nil || pid != 20 || !slices.Equal(f.closed, []uintptr{77}) {
		t.Fatalf("%d %v %v", pid, err, f.closed)
	}
	f.procs = append(f.procs, winProcess{pid: 30, parent: 99, name: exe})
	if _, err := w.Find(); err == nil || !strings.Contains(err.Error(), "2 processes") {
		t.Fatal(err)
	}
	f.procs = f.procs[:2]
	if _, err := w.Find(); !errors.Is(err, ErrNotRunning) {
		t.Fatal(err)
	}
	f.snapErr = errors.New("denied")
	if _, err := w.Find(); !errors.Is(err, f.snapErr) {
		t.Fatal(err)
	}
}

// 自身の整合性レベルが Vectorworks より低ければ押せない。レベルを読めなければ失敗とする。
func TestWindowsComparesTheIntegrityLevels(t *testing.T) {
	f := newFakeWin()
	w := newWindows(f)
	f.levels[42] = 0x2000
	if err := w.CanPress(42); err != nil || !slices.Contains(f.closed, 42) {
		t.Fatalf("%v %v", err, f.closed)
	}
	f.levels[42] = 0x3000
	if err := w.CanPress(42); !errors.Is(err, ErrNotPermitted) {
		t.Fatal(err)
	}
	denied := errors.New("denied")
	for name, set := range map[string]func(){
		"open":        func() { f.openErr = denied },
		"own token":   func() { f.tokenErr[1] = denied },
		"their token": func() { f.tokenErr[42] = denied },
		"label":       func() { f.labelErr = denied },
	} {
		f.openErr, f.tokenErr, f.labelErr = nil, map[uintptr]error{}, nil
		set()
		if err := w.CanPress(42); !errors.Is(err, denied) {
			t.Errorf("%s: %v", name, err)
		}
	}
	f.labelErr = nil
	f.zeroSize = true
	if err := w.CanPress(42); err == nil {
		t.Fatal()
	}
}

// heap はヒープのバイト列（SID を絶対のアドレスで指すため、スタックの移動で指す先が変わらないように）。
var heap = func(n int) []byte {
	b := make([]byte, n)
	kept = append(kept, b)
	return b
}

var kept [][]byte

// 整合性レベルは SID の最後の副権限。SID がバッファの外を指す・副権限が無ければ失敗とする。
func TestParseIntegrity(t *testing.T) {
	buf := heap(40)
	label(buf, 16, 2, 0x3000)
	if level, err := parseIntegrity(buf); err != nil || level != 0x3000 {
		t.Fatalf("%x %v", level, err)
	}
	for name, buf := range map[string][]byte{
		"short":   heap(4),
		"outside": func() []byte { b := heap(40); label(b[:30], 16, 1, 1); return b[:20] }(),
		"before": func() []byte {
			b := heap(40)
			*(*uintptr)(unsafe.Pointer(&b[0])) = uintptr(unsafe.Pointer(&b[0])) - 8
			return b
		}(),
		"no count":  func() []byte { b := heap(40); label(b, 16, 0, 0); return b }(),
		"too short": func() []byte { b := heap(40); label(b, 16, 1, 1); b[17] = 9; return b }(),
	} {
		if _, err := parseIntegrity(buf); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// 押下は BM_CLICK。閉じたかは、窓が無くなったか不可視になったかで判定する。
func TestWindowsPressesAndChecksTheWindow(t *testing.T) {
	f := newFakeWin()
	top, save, cancel := winAlert(f, 42, "")
	w := newWindows(f)
	target := pressTarget{window: top, buttons: []hwnd{save, cancel}}
	if err := w.Press(target, 1); err != nil || !slices.Equal(f.clicked, []hwnd{cancel}) {
		t.Fatalf("%v %v", f.clicked, err)
	}
	if gone, _ := w.Gone(target); gone {
		t.Fatal()
	}
	f.hidden[top] = true
	if gone, _ := w.Gone(target); !gone {
		t.Fatal()
	}
	f.gone[top] = true
	f.hidden[top] = false
	if gone, _ := w.Gone(target); !gone {
		t.Fatal()
	}

	// Press の手順から、最上位のダイアログの既定のボタンを押し、閉じたことを確認する。
	f.gone[top] = false
	pressed, err := Press(winFound{w}, Selector{Default: true}, time.Second, stepClock())
	if err != nil || pressed.Closed || f.clicked[len(f.clicked)-1] != save {
		t.Fatalf("%+v %v", pressed, err)
	}
}

// winFound は Find のみを差し替えた System。
type winFound struct{ *winSystem }

func (winFound) Find() (int, error) { return 42, nil }
