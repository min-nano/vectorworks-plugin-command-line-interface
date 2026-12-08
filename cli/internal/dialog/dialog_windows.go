package dialog

import (
	"sync"
	"syscall"
	"unsafe"
)

// Win32 の関数を呼び出す。判断は win32.go にあり、ここには関数を 1 つずつ呼び出すもののみを置く。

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
	smtoAbortIfHung = 0x0002

	tokenQuery                     = 0x0008
	processQueryLimitedInformation = 0x1000
	tokenIntegrityLevel            = 25
)

// winLib は Win32 の win32API。
type winLib struct{}

// New は OS の System を返す。
func New() System { return newWindows(winLib{}) }

func call(proc *syscall.LazyProc, args ...uintptr) uintptr {
	r, _, _ := proc.Call(args...)
	return r
}

func (winLib) snapshot() (uintptr, error) {
	h, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	return uintptr(h), err
}

func (winLib) process(snapshot uintptr, first bool) (winProcess, error) {
	var entry syscall.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	read := syscall.Process32Next
	if first {
		read = syscall.Process32First
	}
	err := read(syscall.Handle(snapshot), &entry)
	return winProcess{pid: entry.ProcessID, parent: entry.ParentProcessID, name: syscall.UTF16ToString(entry.ExeFile[:])}, err
}

func (winLib) closeHandle(h uintptr) { _ = syscall.CloseHandle(syscall.Handle(h)) }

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

func (winLib) windows() []hwnd {
	enumMu.Lock()
	defer enumMu.Unlock()
	enumerated = nil
	call(procEnumWindows, enumerate, 0)
	return enumerated
}

func (winLib) children(parent hwnd) []hwnd {
	enumMu.Lock()
	defer enumMu.Unlock()
	enumerated = nil
	call(procEnumChildWindows, parent, enumerate, 0)
	return enumerated
}

func (winLib) owner(w hwnd) int {
	var pid uint32
	call(procGetWindowThreadProcessID, w, uintptr(unsafe.Pointer(&pid)))
	return int(pid)
}

func (winLib) className(w hwnd) string {
	buf := make([]uint16, 256)
	n := call(procGetClassNameW, w, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return syscall.UTF16ToString(buf[:n])
}

func (winLib) visible(w hwnd) bool  { return call(procIsWindowVisible, w) != 0 }
func (winLib) enabled(w hwnd) bool  { return call(procIsWindowEnabled, w) != 0 }
func (winLib) exists(w hwnd) bool   { return call(procIsWindow, w) != 0 }
func (winLib) parent(w hwnd) hwnd   { return call(procGetParent, w) }
func (winLib) controlID(w hwnd) int { return int(call(procGetDlgCtrlID, w)) }

func (winLib) send(w hwnd, msg uint32, wparam, lparam uintptr, timeoutMs uint32) (uintptr, bool) {
	var result uintptr
	r := call(procSendMessageTimeoutW, w, uintptr(msg), wparam, lparam, smtoAbortIfHung,
		uintptr(timeoutMs), uintptr(unsafe.Pointer(&result)))
	return result, r != 0
}

func (l winLib) getText(w hwnd, buf []uint16, timeoutMs uint32) (int, bool) {
	n, ok := l.send(w, wmGetText, uintptr(len(buf)), uintptr(unsafe.Pointer(&buf[0])), timeoutMs)
	return int(n), ok
}

func (winLib) currentProcess() uintptr {
	h, _ := syscall.GetCurrentProcess()
	return uintptr(h)
}

func (winLib) openProcess(pid int) (uintptr, error) {
	h, err := syscall.OpenProcess(processQueryLimitedInformation, false, uint32(pid))
	return uintptr(h), err
}

func (winLib) openToken(process uintptr) (uintptr, error) {
	var token syscall.Token
	err := syscall.OpenProcessToken(syscall.Handle(process), tokenQuery, &token)
	return uintptr(token), err
}

func (winLib) integritySize(token uintptr) uint32 {
	var size uint32
	_ = syscall.GetTokenInformation(syscall.Token(token), tokenIntegrityLevel, nil, 0, &size)
	return size
}

func (winLib) integrityLabel(token uintptr, buf []byte) error {
	var size uint32
	return syscall.GetTokenInformation(syscall.Token(token), tokenIntegrityLevel, &buf[0], uint32(len(buf)), &size)
}
