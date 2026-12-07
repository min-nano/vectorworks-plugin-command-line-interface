package dialog

import (
	"encoding/binary"
	"fmt"
	"strings"
	"unicode/utf16"
	"unsafe"

	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/edition"
)

// Windows の手順（Findings「Dialogs from Other Processes」の「CLI への帰結（Windows）」）。ダイアログは
// #32770 の最上位窓で、ボタンは Button の子窓。文字の読み取りと押下のみが Vectorworks のスレッドを要する
// ので、SendMessageTimeout で上限を付け、応答が無ければ ErrBusy とする。Win32 の呼び出しは win32API
// （dialog_windows.go）にあり、判断はこのファイルにあるため、擬似の win32API で全ての OS のテストが
// 検証する。

type hwnd = uintptr

const (
	wmGetTextLength = 0x000E
	bmClick         = 0x00F5
	dmGetDefID      = 0x0400
	dcHasDefID      = 0x534B
	idCancel        = 2

	// readTimeoutMs は文字の読み取りの上限（Vectorworks のスレッドが塞がっていれば応答しない。
	// Findings では塞がっている間 2 秒で失敗した）。
	readTimeoutMs = 2000
	// pressTimeoutMs は BM_CLICK の上限（押した結果、次のダイアログが表示されると戻らない。過ぎても
	// 押したものとし、閉じたかは Gone で確認する）。
	pressTimeoutMs = 2000
)

// winProcess はプロセスの一覧の項目。
type winProcess struct {
	pid, parent uint32
	name        string
}

// win32API は Win32 の呼び出し。いずれも関数を 1 つずつ呼び出すのみとし、分岐を持たない（判断は
// winSystem に置く）。
type win32API interface {
	// snapshot はプロセスの一覧（CreateToolhelp32Snapshot）。closeHandle で閉じる。
	snapshot() (uintptr, error)
	// process は一覧の最初（first）か次の項目。無ければ失敗。
	process(snapshot uintptr, first bool) (winProcess, error)
	closeHandle(h uintptr)
	// windows は最上位窓を上から順に（EnumWindows）。
	windows() []hwnd
	// children は子孫の窓（EnumChildWindows）。
	children(w hwnd) []hwnd
	// owner は窓のプロセスの ID。
	owner(w hwnd) int
	className(w hwnd) string
	visible(w hwnd) bool
	enabled(w hwnd) bool
	exists(w hwnd) bool
	parent(w hwnd) hwnd
	controlID(w hwnd) int
	// send は SendMessageTimeout（SMTO_ABORTIFHUNG）。応答が無ければ（失敗も含めて）偽。lastError は
	// 当てにならないので区別しない（Findings）。
	send(w hwnd, msg uint32, wparam, lparam uintptr, timeoutMs uint32) (uintptr, bool)
	// getText は WM_GETTEXT で buf に書き込み、文字数を返す（send と同じく上限付き）。
	getText(w hwnd, buf []uint16, timeoutMs uint32) (int, bool)
	currentProcess() uintptr
	// openProcess は PROCESS_QUERY_LIMITED_INFORMATION で開く。closeHandle で閉じる。
	openProcess(pid int) (uintptr, error)
	// openToken はプロセスのトークン（TOKEN_QUERY）。closeHandle で閉じる。
	openToken(process uintptr) (uintptr, error)
	// integritySize は TokenIntegrityLevel に必要なバイト数（0 は失敗）。
	integritySize(token uintptr) uint32
	// integrityLabel は TokenIntegrityLevel（TOKEN_MANDATORY_LABEL）を buf に書き込む。
	integrityLabel(token uintptr, buf []byte) error
}

// winSystem は Windows の System。
type winSystem struct {
	api win32API
	// exe は Vectorworks の実行ファイルの名前（Vectorworks2026.exe）。
	exe string
}

func newWindows(api win32API) *winSystem {
	return &winSystem{api: api, exe: "Vectorworks" + edition.Year + ".exe"}
}

// Find は Vectorworks のプロセスを探索する。同じ名前の子プロセスが 3 つあるため、親が同じ名前でない
// ものを本体とする（Findings の「VW のプロセスを名前で選ばない」）。
func (w *winSystem) Find() (int, error) {
	snapshot, err := w.api.snapshot()
	if err != nil {
		return 0, fmt.Errorf("list the processes: %w", err)
	}
	defer w.api.closeHandle(snapshot)
	names := map[uint32]string{}
	parents := map[uint32]uint32{}
	for p, err := w.api.process(snapshot, true); err == nil; p, err = w.api.process(snapshot, false) {
		names[p.pid] = p.name
		parents[p.pid] = p.parent
	}
	var found []int
	for pid, name := range names {
		if !strings.EqualFold(name, w.exe) {
			continue
		}
		if parent, ok := names[parents[pid]]; ok && strings.EqualFold(parent, w.exe) {
			continue
		}
		found = append(found, int(pid))
	}
	switch len(found) {
	case 0:
		return 0, ErrNotRunning
	case 1:
		return found[0], nil
	default:
		return 0, fmt.Errorf("%d processes of %s are running", len(found), w.exe)
	}
}

func (w *winSystem) text(h hwnd) (string, error) {
	n, ok := w.api.send(h, wmGetTextLength, 0, 0, readTimeoutMs)
	if !ok {
		return "", ErrBusy
	}
	buf := make([]uint16, n+1)
	got, ok := w.api.getText(h, buf, readTimeoutMs)
	if !ok {
		return "", ErrBusy
	}
	return string(utf16.Decode(buf[:got])), nil
}

// directChildren は窓の直下の、可視の class の子窓。
func (w *winSystem) directChildren(parent hwnd, class string) []hwnd {
	var out []hwnd
	for _, child := range w.api.children(parent) {
		if w.api.parent(child) == parent && w.api.className(child) == class && w.api.visible(child) {
			out = append(out, child)
		}
	}
	return out
}

// Dialogs は可視の #32770 で可視の Button を持つ最上位窓を、EnumWindows の順（上から）に返す
// （Findings の「窓の見分け（Windows）」。起動のときから居る窓と進み具合の窓はボタンが不可視）。
func (w *winSystem) Dialogs(pid int) ([]Window, []Dialog, error) {
	var windows []Window
	var dialogs []Dialog
	for _, top := range w.api.windows() {
		if w.api.owner(top) != pid || w.api.className(top) != "#32770" || !w.api.visible(top) {
			continue
		}
		buttons := w.directChildren(top, "Button")
		if len(buttons) == 0 {
			continue
		}
		d, err := w.dialog(top, buttons)
		if err != nil {
			return nil, nil, err
		}
		// 押せるのは最上位で有効な窓のみ（重なった下の窓は無効で、上の窓の owner になる）。
		d.Pressable = len(dialogs) == 0 && w.api.enabled(top)
		windows = append(windows, pressTarget{window: top, buttons: buttons})
		dialogs = append(dialogs, d)
	}
	return windows, dialogs, nil
}

// dialog は窓の題・文言・ボタンを読み取る。
func (w *winSystem) dialog(top hwnd, buttons []hwnd) (Dialog, error) {
	title, err := w.text(top)
	if err != nil {
		return Dialog{}, err
	}
	d := Dialog{Title: title, Text: []string{}, Buttons: []Button{}}
	defID := -1
	r, ok := w.api.send(top, dmGetDefID, 0, 0, readTimeoutMs)
	if !ok {
		return Dialog{}, ErrBusy
	}
	if r>>16 == dcHasDefID {
		defID = int(r & 0xFFFF)
	}
	for _, static := range w.directChildren(top, "Static") {
		s, err := w.text(static)
		if err != nil {
			return Dialog{}, err
		}
		if s = strings.TrimRight(s, "\r\n"); strings.TrimSpace(s) != "" {
			d.Text = append(d.Text, s)
		}
	}
	for _, b := range buttons {
		title, err := w.text(b)
		if err != nil {
			return Dialog{}, err
		}
		id := w.api.controlID(b)
		d.Buttons = append(d.Buttons, Button{
			Title: title, ID: &id, Default: id == defID, Cancel: id == idCancel, Enabled: w.api.enabled(b),
		})
	}
	return d, nil
}

type pressTarget struct {
	window  hwnd
	buttons []hwnd
}

// parseIntegrity は TOKEN_MANDATORY_LABEL から整合性レベル（SID の最後の副権限）を読み取る。先頭は
// SID_AND_ATTRIBUTES（SID へのポインタ）で、SID は buf の後方にある。SID は改訂（1 バイト）・副権限の
// 数（1 バイト）・識別子の権限（6 バイト）・副権限（4 バイトずつ）。
func parseIntegrity(buf []byte) (uint32, error) {
	bad := fmt.Errorf("read the integrity level")
	if len(buf) < int(unsafe.Sizeof(uintptr(0))) {
		return 0, bad
	}
	sid := *(*uintptr)(unsafe.Pointer(&buf[0]))
	base := uintptr(unsafe.Pointer(&buf[0]))
	if sid < base || sid-base > uintptr(len(buf)) || sid-base+8 > uintptr(len(buf)) {
		return 0, bad
	}
	at := sid - base
	count := uintptr(buf[at+1])
	last := at + 8 + (count-1)*4
	if count == 0 || last+4 > uintptr(len(buf)) {
		return 0, bad
	}
	return binary.LittleEndian.Uint32(buf[last : last+4]), nil
}

// integrity はプロセスの整合性レベル。
func (w *winSystem) integrity(process uintptr) (uint32, error) {
	token, err := w.api.openToken(process)
	if err != nil {
		return 0, err
	}
	defer w.api.closeHandle(token)
	size := w.api.integritySize(token)
	if size == 0 {
		return 0, fmt.Errorf("read the integrity level")
	}
	buf := make([]byte, size)
	if err := w.api.integrityLabel(token, buf); err != nil {
		return 0, err
	}
	return parseIntegrity(buf)
}

// CanPress は、自身の整合性レベルが Vectorworks より低ければ ErrNotPermitted を返す（読めるが、
// BM_CLICK はアクセス拒否で失敗する。Findings の「昇格（UIPI。Windows）」）。
func (w *winSystem) CanPress(pid int) error {
	own, err := w.integrity(w.api.currentProcess())
	if err != nil {
		return err
	}
	process, err := w.api.openProcess(pid)
	if err != nil {
		return fmt.Errorf("open the process of Vectorworks: %w", err)
	}
	defer w.api.closeHandle(process)
	theirs, err := w.integrity(process)
	if err != nil {
		return err
	}
	if own < theirs {
		return fmt.Errorf("%w: Vectorworks runs as administrator (integrity 0x%x); run %s as administrator too (integrity 0x%x)",
			ErrNotPermitted, theirs, edition.Command, own)
	}
	return nil
}

// Press は BM_CLICK を送る。応答を待ちきれなくても（押した結果、次のダイアログが表示された場合など）
// 押したものとする。
func (w *winSystem) Press(window Window, button int) error {
	target := window.(pressTarget)
	w.api.send(target.buttons[button], bmClick, 0, 0, pressTimeoutMs)
	return nil
}

// Gone は窓が無くなったか不可視になったか（押された下の窓は不可視のまま残る。Findings）。
func (w *winSystem) Gone(window Window) (bool, error) {
	h := window.(pressTarget).window
	return !w.api.exists(h) || !w.api.visible(h), nil
}
