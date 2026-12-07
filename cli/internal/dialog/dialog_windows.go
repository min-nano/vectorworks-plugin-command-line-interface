package dialog

import (
	"encoding/binary"
	"fmt"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/edition"
)

// Windows の実装（Findings「Dialogs from Other Processes」の「CLI への帰結（Windows）」）。
// ダイアログは #32770 の最上位窓で、ボタンは Button の子窓。文字の読み取りと押下のみが Vectorworks の
// スレッドを要するので、SendMessageTimeout で上限を付け、応答が無ければ ErrBusy とする。

var (
	user32 = syscall.NewLazyDLL("user32.dll")

	procEnumWindows              = user32.NewProc("EnumWindows")
	procEnumChildWindows         = user32.NewProc("EnumChildWindows")
	procGetWindowThreadProcessID = user32.NewProc("GetWindowThreadProcessId")
	procIsWindowVisible          = user32.NewProc("IsWindowVisible")
	procIsWindowEnabled          = user32.NewProc("IsWindowEnabled")
	procIsWindow                 = user32.NewProc("IsWindow")
	procGetClassNameW            = user32.NewProc("GetClassNameW")
	procGetDlgCtrlID             = user32.NewProc("GetDlgCtrlID")
	procGetParent                = user32.NewProc("GetParent")
	procSendMessageTimeoutW      = user32.NewProc("SendMessageTimeoutW")
)

const (
	wmGetText       = 0x000D
	wmGetTextLength = 0x000E
	bmClick         = 0x00F5
	dmGetDefID      = 0x0400
	dcHasDefID      = 0x534B
	idCancel        = 2

	smtoAbortIfHung = 0x0002
	// readTimeoutMs は文字の読み取りの上限（Vectorworks のスレッドが塞がっていれば応答しない。
	// Findings では塞がっている間 2 秒で失敗した）。
	readTimeoutMs = 2000
	// pressTimeoutMs は BM_CLICK の上限（押した結果、次のダイアログが表示されると戻らない。過ぎても
	// 押したものとし、閉じたかは Gone で確認する）。
	pressTimeoutMs = 2000

	tokenQuery                     = 0x0008
	processQueryLimitedInformation = 0x1000
	tokenIntegrityLevel            = 25
)

// exeName は Vectorworks の実行ファイルの名前（Vectorworks2026.exe）。
var exeName = "Vectorworks" + edition.Year + ".exe"

type windowsSystem struct{}

// New は OS の System を返す。
func New() System { return windowsSystem{} }

// Find は Vectorworks のプロセスを探索する。同じ名前の子プロセスが 3 つあるため、親が同じ名前でない
// ものを本体とする（Findings の「VW のプロセスを名前で選ばない」）。
func (windowsSystem) Find() (int, error) {
	snapshot, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0, fmt.Errorf("list the processes: %w", err)
	}
	defer syscall.CloseHandle(snapshot)
	names := map[uint32]string{}
	parents := map[uint32]uint32{}
	var entry syscall.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err = syscall.Process32First(snapshot, &entry); err == nil; err = syscall.Process32Next(snapshot, &entry) {
		names[entry.ProcessID] = syscall.UTF16ToString(entry.ExeFile[:])
		parents[entry.ProcessID] = entry.ParentProcessID
	}
	var found []int
	for pid, name := range names {
		if !strings.EqualFold(name, exeName) {
			continue
		}
		if parent, ok := names[parents[pid]]; ok && strings.EqualFold(parent, exeName) {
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
		return 0, fmt.Errorf("%d processes of %s are running", len(found), exeName)
	}
}

type hwnd = uintptr

func call(proc *syscall.LazyProc, args ...uintptr) uintptr {
	r, _, _ := proc.Call(args...)
	return r
}

func className(w hwnd) string {
	buf := make([]uint16, 256)
	n := call(procGetClassNameW, w, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return syscall.UTF16ToString(buf[:n])
}

func visible(w hwnd) bool { return call(procIsWindowVisible, w) != 0 }
func enabled(w hwnd) bool { return call(procIsWindowEnabled, w) != 0 }

// send は SendMessageTimeout。応答が無ければ（失敗も含めて）ErrBusy。
func send(w hwnd, msg uint32, wparam, lparam uintptr, timeoutMs uint32) (uintptr, error) {
	var result uintptr
	r := call(procSendMessageTimeoutW, w, uintptr(msg), wparam, lparam, smtoAbortIfHung,
		uintptr(timeoutMs), uintptr(unsafe.Pointer(&result)))
	if r == 0 {
		// lastError は当てにならないので区別しない（Findings）。
		return 0, ErrBusy
	}
	return result, nil
}

func text(w hwnd) (string, error) {
	n, err := send(w, wmGetTextLength, 0, 0, readTimeoutMs)
	if err != nil {
		return "", err
	}
	buf := make([]uint16, n+1)
	got, err := send(w, wmGetText, uintptr(len(buf)), uintptr(unsafe.Pointer(&buf[0])), readTimeoutMs)
	if err != nil {
		return "", err
	}
	return syscall.UTF16ToString(buf[:got]), nil
}

// enumerated は EnumWindows・EnumChildWindows の結果。コールバックは 1 つのみ作成する
// （syscall.NewCallback は解放されず、作成できる数に上限があるため）。列挙は enumMu で直列にする。
var (
	enumMu     sync.Mutex
	enumerated []hwnd
	enumerate  = syscall.NewCallback(func(w hwnd, _ uintptr) uintptr {
		enumerated = append(enumerated, w)
		return 1
	})
)

func children(parent hwnd) []hwnd {
	enumMu.Lock()
	defer enumMu.Unlock()
	enumerated = nil
	call(procEnumChildWindows, parent, enumerate, 0)
	return enumerated
}

func topWindows(pid int) []hwnd {
	enumMu.Lock()
	enumerated = nil
	call(procEnumWindows, enumerate, 0)
	all := enumerated
	enumMu.Unlock()
	var out []hwnd
	for _, w := range all {
		var owner uint32
		call(procGetWindowThreadProcessID, w, uintptr(unsafe.Pointer(&owner)))
		if int(owner) == pid {
			out = append(out, w)
		}
	}
	return out
}

// buttonWindows は可視の Button の子窓（ダイアログ自身の直下のもの）。
func buttonWindows(w hwnd) []hwnd {
	var out []hwnd
	for _, child := range children(w) {
		if call(procGetParent, child) == w && className(child) == "Button" && visible(child) {
			out = append(out, child)
		}
	}
	return out
}

// Dialogs は可視の #32770 で可視の Button を持つ最上位窓を、EnumWindows の順（上から）に返す
// （Findings の「窓の見分け（Windows）」。起動のときから居る窓と進み具合の窓はボタンが不可視）。
func (windowsSystem) Dialogs(pid int) ([]Window, []Dialog, error) {
	var windows []Window
	var dialogs []Dialog
	for _, w := range topWindows(pid) {
		if className(w) != "#32770" || !visible(w) {
			continue
		}
		buttons := buttonWindows(w)
		if len(buttons) == 0 {
			continue
		}
		title, err := text(w)
		if err != nil {
			return nil, nil, err
		}
		d := Dialog{Title: title, Text: []string{}, Buttons: []Button{}}
		defID := -1
		if r, err := send(w, dmGetDefID, 0, 0, readTimeoutMs); err == nil && (r>>16) == dcHasDefID {
			defID = int(r & 0xFFFF)
		}
		for _, child := range children(w) {
			if call(procGetParent, child) != w || className(child) != "Static" || !visible(child) {
				continue
			}
			s, err := text(child)
			if err != nil {
				return nil, nil, err
			}
			if s = strings.TrimRight(s, "\r\n"); strings.TrimSpace(s) != "" {
				d.Text = append(d.Text, s)
			}
		}
		for _, b := range buttons {
			title, err := text(b)
			if err != nil {
				return nil, nil, err
			}
			id := int(call(procGetDlgCtrlID, b))
			d.Buttons = append(d.Buttons, Button{
				Title: title, ID: &id, Default: id == defID, Cancel: id == idCancel, Enabled: enabled(b),
			})
		}
		// 押せるのは最上位で有効な窓のみ（重なった下の窓は無効で、上の窓の owner になる）。
		d.Pressable = len(dialogs) == 0 && enabled(w)
		windows = append(windows, pressTarget{window: w, buttons: buttons})
		dialogs = append(dialogs, d)
	}
	return windows, dialogs, nil
}

type pressTarget struct {
	window  hwnd
	buttons []hwnd
}

// integrity はプロセスのトークンの整合性レベル（SID の最後の副権限）。
func integrity(process syscall.Handle) (uint32, error) {
	var token syscall.Token
	if err := syscall.OpenProcessToken(process, tokenQuery, &token); err != nil {
		return 0, err
	}
	defer token.Close()
	var size uint32
	_ = syscall.GetTokenInformation(token, tokenIntegrityLevel, nil, 0, &size)
	if size == 0 {
		return 0, fmt.Errorf("read the integrity level")
	}
	buf := make([]byte, size)
	if err := syscall.GetTokenInformation(token, tokenIntegrityLevel, &buf[0], size, &size); err != nil {
		return 0, err
	}
	// TOKEN_MANDATORY_LABEL の先頭は SID_AND_ATTRIBUTES（SID へのポインタ）で、SID はバッファの後方に
	// ある。SID は改訂（1 バイト）・副権限の数（1 バイト）・識別子の権限（6 バイト）・副権限（4 バイトずつ）。
	at := *(*uintptr)(unsafe.Pointer(&buf[0])) - uintptr(unsafe.Pointer(&buf[0]))
	if at+8 > uintptr(len(buf)) {
		return 0, fmt.Errorf("read the integrity level")
	}
	count := uintptr(buf[at+1])
	last := at + 8 + (count-1)*4
	if count == 0 || last+4 > uintptr(len(buf)) {
		return 0, fmt.Errorf("read the integrity level")
	}
	return binary.LittleEndian.Uint32(buf[last : last+4]), nil
}

// CanPress は、自身の整合性レベルが Vectorworks より低ければ ErrNotPermitted を返す（読めるが、
// BM_CLICK はアクセス拒否で失敗する。Findings の「昇格（UIPI。Windows）」）。
func (windowsSystem) CanPress(pid int) error {
	self, err := syscall.GetCurrentProcess()
	if err != nil {
		return err
	}
	own, err := integrity(self)
	if err != nil {
		return err
	}
	process, err := syscall.OpenProcess(processQueryLimitedInformation, false, uint32(pid))
	if err != nil {
		return fmt.Errorf("open the process of Vectorworks: %w", err)
	}
	defer syscall.CloseHandle(process)
	theirs, err := integrity(process)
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
func (windowsSystem) Press(window Window, button int) error {
	target := window.(pressTarget)
	_, _ = send(target.buttons[button], bmClick, 0, 0, pressTimeoutMs)
	return nil
}

// Gone は窓が無くなったか不可視になったか（押された下の窓は不可視のまま残る。Findings）。
func (windowsSystem) Gone(window Window) (bool, error) {
	w := window.(pressTarget).window
	return call(procIsWindow, w) == 0 || !visible(w), nil
}
