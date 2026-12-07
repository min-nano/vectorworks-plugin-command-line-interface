package dialog

import (
	"fmt"
	"strings"
	"sync"

	"github.com/ebitengine/purego"

	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/edition"
)

// mac の実装（Findings「Dialogs from Other Processes」の「CLI への帰結（mac）」）。アクセシビリティ
// （AX）の C の関数を purego で呼び出す（CLI は cgo を使用しない）。
//
//   - 許可は責任プロセス（通常は CLI を起動した端末・アプリ）について判定される。許可が無ければ AX は
//     全て apiDisabled を返すので、事前に AXIsProcessTrusted で判定する（画面は表示されない）。
//   - モーダルのダイアログは AXModal が真の窓（AXSubrole の AXDialog はパレットも名乗る）。ボタンの無い
//     窓（進み具合）は除く。AXWindows の先頭が最上位。
//   - cannotComplete（-25204）は Vectorworks のメインスレッドが処理の最中であることを表す（ダイアログの
//     最中は AX は応答する）。

type cfRef = uintptr

const (
	axSuccess          = 0
	axInvalidUIElement = -25202
	axCannotComplete   = -25204
	axAPIDisabled      = -25211
	axNoValue          = -25212
	axAttrUnsupported  = -25205
	// axNotImplemented は AX を実装しないプロセス（窓を持たない CLI など）が返す。Vectorworks は返さない
	// ため種類に対応させず、テストが自身のプロセスを読むときにのみ判定する。
	axNotImplemented = -25208

	cfStringEncodingUTF8 = 0x08000100
	// messagingTimeout は 1 回の問い合わせの上限（秒）。既定は約 1.5〜3 秒。
	messagingTimeout = float32(2)
	// maxDepth はボタンと文言を探索する子の深さの上限。
	maxDepth = 6
)

var (
	loadOnce sync.Once
	loadErr  error

	axIsProcessTrusted             func() bool
	axUIElementCreateApplication   func(pid int32) cfRef
	axUIElementCopyAttributeValue  func(element, attribute cfRef, value *cfRef) int32
	axUIElementPerformAction       func(element, action cfRef) int32
	axUIElementSetMessagingTimeout func(element cfRef, seconds float32) int32

	cfRelease                         func(ref cfRef)
	cfEqual                           func(a, b cfRef) bool
	cfGetTypeID                       func(ref cfRef) uint
	cfStringGetTypeID                 func() uint
	cfArrayGetTypeID                  func() uint
	cfBooleanGetTypeID                func() uint
	cfStringCreateWithCString         func(alloc cfRef, s string, encoding uint32) cfRef
	cfStringGetLength                 func(s cfRef) int
	cfStringGetMaximumSizeForEncoding func(length int, encoding uint32) int
	cfStringGetCString                func(s cfRef, buf *byte, size int, encoding uint32) bool
	cfArrayGetCount                   func(a cfRef) int
	cfArrayGetValueAtIndex            func(a cfRef, i int) cfRef
	cfBooleanGetValue                 func(b cfRef) bool

	procListAllPids func(buf *int32, size int32) int32
	procPidPath     func(pid int32, buf *byte, size uint32) int32

	attrNames = map[string]cfRef{}
)

func load() error {
	loadOnce.Do(func() {
		ax, err := purego.Dlopen("/System/Library/Frameworks/ApplicationServices.framework/ApplicationServices", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			loadErr = fmt.Errorf("load ApplicationServices: %w", err)
			return
		}
		cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			loadErr = fmt.Errorf("load CoreFoundation: %w", err)
			return
		}
		sys, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			loadErr = fmt.Errorf("load libSystem: %w", err)
			return
		}
		purego.RegisterLibFunc(&axIsProcessTrusted, ax, "AXIsProcessTrusted")
		purego.RegisterLibFunc(&axUIElementCreateApplication, ax, "AXUIElementCreateApplication")
		purego.RegisterLibFunc(&axUIElementCopyAttributeValue, ax, "AXUIElementCopyAttributeValue")
		purego.RegisterLibFunc(&axUIElementPerformAction, ax, "AXUIElementPerformAction")
		purego.RegisterLibFunc(&axUIElementSetMessagingTimeout, ax, "AXUIElementSetMessagingTimeout")
		purego.RegisterLibFunc(&cfRelease, cf, "CFRelease")
		purego.RegisterLibFunc(&cfEqual, cf, "CFEqual")
		purego.RegisterLibFunc(&cfGetTypeID, cf, "CFGetTypeID")
		purego.RegisterLibFunc(&cfStringGetTypeID, cf, "CFStringGetTypeID")
		purego.RegisterLibFunc(&cfArrayGetTypeID, cf, "CFArrayGetTypeID")
		purego.RegisterLibFunc(&cfBooleanGetTypeID, cf, "CFBooleanGetTypeID")
		purego.RegisterLibFunc(&cfStringCreateWithCString, cf, "CFStringCreateWithCString")
		purego.RegisterLibFunc(&cfStringGetLength, cf, "CFStringGetLength")
		purego.RegisterLibFunc(&cfStringGetMaximumSizeForEncoding, cf, "CFStringGetMaximumSizeForEncoding")
		purego.RegisterLibFunc(&cfStringGetCString, cf, "CFStringGetCString")
		purego.RegisterLibFunc(&cfArrayGetCount, cf, "CFArrayGetCount")
		purego.RegisterLibFunc(&cfArrayGetValueAtIndex, cf, "CFArrayGetValueAtIndex")
		purego.RegisterLibFunc(&cfBooleanGetValue, cf, "CFBooleanGetValue")
		purego.RegisterLibFunc(&procListAllPids, sys, "proc_listallpids")
		purego.RegisterLibFunc(&procPidPath, sys, "proc_pidpath")
	})
	return loadErr
}

// cfString は名前の CFString（解放せずに保持する。属性の名前は限られた数のみ）。
func cfString(name string) cfRef {
	if s, ok := attrNames[name]; ok {
		return s
	}
	s := cfStringCreateWithCString(0, name, cfStringEncodingUTF8)
	attrNames[name] = s
	return s
}

func goString(s cfRef) string {
	if s == 0 || cfGetTypeID(s) != cfStringGetTypeID() {
		return ""
	}
	size := cfStringGetMaximumSizeForEncoding(cfStringGetLength(s), cfStringEncodingUTF8) + 1
	buf := make([]byte, size)
	if !cfStringGetCString(s, &buf[0], size, cfStringEncodingUTF8) {
		return ""
	}
	return strings.TrimRight(string(buf), "\x00")
}

// axError は AX の失敗を種類に対応させる。
func axError(code int32, what string) error {
	switch code {
	case axAPIDisabled:
		return fmt.Errorf("%w: grant Accessibility (System Settings > Privacy & Security > Accessibility) "+
			"to the app that runs %s (the terminal, or the app that started it)", ErrNotPermitted, edition.Command)
	case axCannotComplete:
		return ErrBusy
	default:
		return fmt.Errorf("read %s: AX error %d", what, code)
	}
}

// attr は属性の値（呼び出し元が解放する）。値が無い・対応しない属性は 0 で、失敗としない。
func attr(element cfRef, name string) (cfRef, error) {
	var value cfRef
	code := axUIElementCopyAttributeValue(element, cfString(name), &value)
	switch code {
	case axSuccess:
		return value, nil
	case axNoValue, axAttrUnsupported:
		return 0, nil
	default:
		return 0, axError(code, name)
	}
}

func attrString(element cfRef, name string) (string, error) {
	v, err := attr(element, name)
	if err != nil || v == 0 {
		return "", err
	}
	defer cfRelease(v)
	return goString(v), nil
}

func attrBool(element cfRef, name string) (bool, error) {
	v, err := attr(element, name)
	if err != nil || v == 0 {
		return false, err
	}
	defer cfRelease(v)
	return cfGetTypeID(v) == cfBooleanGetTypeID() && cfBooleanGetValue(v), nil
}

// elements は配列の属性の要素（各要素を保持したまま返す。呼び出し元が release で解放する）。
func elements(element cfRef, name string) ([]cfRef, cfRef, error) {
	v, err := attr(element, name)
	if err != nil || v == 0 {
		return nil, 0, err
	}
	if cfGetTypeID(v) != cfArrayGetTypeID() {
		cfRelease(v)
		return nil, 0, nil
	}
	n := cfArrayGetCount(v)
	out := make([]cfRef, n)
	for i := range n {
		out[i] = cfArrayGetValueAtIndex(v, i)
	}
	return out, v, nil
}

type darwinSystem struct{}

// New は OS の System を返す。
func New() System { return darwinSystem{} }

// appPath は Vectorworks の実行ファイルのパスに含まれる部分（/Vectorworks 2026.app/Contents/MacOS/）。
var appPath = "/" + edition.Product + ".app/Contents/MacOS/"

// Find は実行ファイルのパスが Vectorworks のアプリの中にあるプロセスを探索する。
func (darwinSystem) Find() (int, error) {
	if err := load(); err != nil {
		return 0, err
	}
	n := procListAllPids(nil, 0)
	if n <= 0 {
		return 0, fmt.Errorf("list the processes")
	}
	pids := make([]int32, n+64)
	n = procListAllPids(&pids[0], int32(len(pids)*4))
	if n <= 0 {
		return 0, fmt.Errorf("list the processes")
	}
	var found []int
	buf := make([]byte, 4096)
	for _, pid := range pids[:min(int(n), len(pids))] {
		if pid <= 0 {
			continue
		}
		size := procPidPath(pid, &buf[0], uint32(len(buf)))
		if size <= 0 {
			continue
		}
		if strings.Contains(string(buf[:size]), appPath) {
			found = append(found, int(pid))
		}
	}
	switch len(found) {
	case 0:
		return 0, ErrNotRunning
	case 1:
		return found[0], nil
	default:
		return 0, fmt.Errorf("%d processes of %s are running", len(found), edition.Product)
	}
}

// application は pid のアプリの AX の要素（呼び出し元が解放する）。許可が無ければ ErrNotPermitted。
func application(pid int) (cfRef, error) {
	if err := load(); err != nil {
		return 0, err
	}
	if !axIsProcessTrusted() {
		return 0, axError(axAPIDisabled, "")
	}
	app := axUIElementCreateApplication(int32(pid))
	if app == 0 {
		return 0, fmt.Errorf("create the AX element of %d", pid)
	}
	axUIElementSetMessagingTimeout(app, messagingTimeout)
	return app, nil
}

// macWindow は押す対象の窓（窓とボタンの要素を保持する。プロセスの終了まで解放しない。CLI は 1 回の
// 呼び出しで終了するため）。
type macWindow struct {
	window  cfRef
	buttons []cfRef
}

// windowControls は窓の制御ボタン（閉じる・最小化など）の AXSubrole。ボタンに含めない（閉じるボタンは
// 開発元不明のプラグインのダイアログでは終了にあたる）。
var windowControls = map[string]bool{
	"AXCloseButton": true, "AXMinimizeButton": true, "AXZoomButton": true, "AXFullScreenButton": true,
}

// collect は element の子孫のボタンと文言を、AXChildren の順に集める。
func collect(element cfRef, depth int, texts *[]string, buttons *[]cfRef) error {
	if depth > maxDepth {
		return nil
	}
	children, array, err := elements(element, "AXChildren")
	if err != nil || array == 0 {
		return err
	}
	for _, child := range children {
		role, err := attrString(child, "AXRole")
		if err != nil {
			return err
		}
		switch role {
		case "AXButton":
			subrole, err := attrString(child, "AXSubrole")
			if err != nil {
				return err
			}
			if !windowControls[subrole] {
				*buttons = append(*buttons, child)
			}
			continue
		case "AXStaticText":
			value, err := attrString(child, "AXValue")
			if err != nil {
				return err
			}
			if strings.TrimSpace(value) != "" {
				*texts = append(*texts, value)
			}
			continue
		}
		if err := collect(child, depth+1, texts, buttons); err != nil {
			return err
		}
	}
	// 配列は解放せず保持する（要素を押す対象として保持するため）。
	return nil
}

// Dialogs は AXWindows のうち AXModal が真で、ボタンを持つ窓を配列の順に返す。
func (darwinSystem) Dialogs(pid int) ([]Window, []Dialog, error) {
	app, err := application(pid)
	if err != nil {
		return nil, nil, err
	}
	windows, array, err := elements(app, "AXWindows")
	if err != nil || array == 0 {
		return nil, nil, err
	}
	var out []Window
	var dialogs []Dialog
	for _, w := range windows {
		modal, err := attrBool(w, "AXModal")
		if err != nil {
			return nil, nil, err
		}
		if !modal {
			continue
		}
		var texts []string
		var buttons []cfRef
		if err := collect(w, 0, &texts, &buttons); err != nil {
			return nil, nil, err
		}
		if len(buttons) == 0 {
			continue
		}
		title, err := attrString(w, "AXTitle")
		if err != nil {
			return nil, nil, err
		}
		def, err := attr(w, "AXDefaultButton")
		if err != nil {
			return nil, nil, err
		}
		cancel, err := attr(w, "AXCancelButton")
		if err != nil {
			return nil, nil, err
		}
		d := Dialog{Title: title, Text: []string{}, Buttons: []Button{}, Pressable: len(dialogs) == 0}
		if texts != nil {
			d.Text = texts
		}
		for _, b := range buttons {
			title, err := attrString(b, "AXTitle")
			if err != nil {
				return nil, nil, err
			}
			identifier, err := attrString(b, "AXIdentifier")
			if err != nil {
				return nil, nil, err
			}
			on, err := attrBool(b, "AXEnabled")
			if err != nil {
				return nil, nil, err
			}
			d.Buttons = append(d.Buttons, Button{
				Title: title, Identifier: identifier, Enabled: on,
				Default: def != 0 && cfEqual(def, b), Cancel: cancel != 0 && cfEqual(cancel, b),
			})
		}
		if def != 0 {
			cfRelease(def)
		}
		if cancel != 0 {
			cfRelease(cancel)
		}
		out = append(out, macWindow{window: w, buttons: buttons})
		dialogs = append(dialogs, d)
	}
	return out, dialogs, nil
}

// CanPress は、読み取れれば押せる（mac の許可は読み取りと押下で同じ）。
func (darwinSystem) CanPress(int) error { return nil }

// Press は AXPress を実行する（Vectorworks を前面にしない）。
func (darwinSystem) Press(window Window, button int) error {
	target := window.(macWindow)
	code := axUIElementPerformAction(target.buttons[button], cfString("AXPress"))
	if code != axSuccess && code != axCannotComplete {
		return axError(code, "AXPress")
	}
	return nil
}

// Gone は窓の AXRole を問い合わせ、invalidUIElement ならば閉じたとする（cannotComplete は ErrBusy。
// 閉じたかは不明）。
func (darwinSystem) Gone(window Window) (bool, error) {
	var value cfRef
	code := axUIElementCopyAttributeValue(window.(macWindow).window, cfString("AXRole"), &value)
	switch code {
	case axSuccess:
		cfRelease(value)
		return false, nil
	case axInvalidUIElement:
		return true, nil
	default:
		return false, axError(code, "AXRole")
	}
}
