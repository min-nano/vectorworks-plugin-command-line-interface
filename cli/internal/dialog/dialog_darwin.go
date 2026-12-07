package dialog

import (
	"fmt"
	"sync"

	"github.com/ebitengine/purego"
)

// mac の AX・CoreFoundation・libproc の C の関数を purego で呼び出す（CLI は cgo を使用しない）。判断は
// ax.go にあり、ここには関数を 1 つずつ呼び出すもののみを置く。

const cfStringEncodingUTF8 = 0x08000100

var (
	loadOnce sync.Once
	loadErr  error

	axIsProcessTrusted             func() bool
	axUIElementCreateApplication   func(pid int32) axRef
	axUIElementCopyAttributeValue  func(element, attribute axRef, value *axRef) int32
	axUIElementPerformAction       func(element, action axRef) int32
	axUIElementSetMessagingTimeout func(element axRef, seconds float32) int32

	cfRelease                         func(ref axRef)
	cfEqual                           func(a, b axRef) bool
	cfGetTypeID                       func(ref axRef) uint
	cfStringGetTypeID                 func() uint
	cfArrayGetTypeID                  func() uint
	cfBooleanGetTypeID                func() uint
	cfStringCreateWithCString         func(alloc axRef, s string, encoding uint32) axRef
	cfStringGetLength                 func(s axRef) int
	cfStringGetMaximumSizeForEncoding func(length int, encoding uint32) int
	cfStringGetCString                func(s axRef, buf *byte, size int, encoding uint32) bool
	cfArrayGetCount                   func(a axRef) int
	cfArrayGetValueAtIndex            func(a axRef, i int) axRef
	cfBooleanGetValue                 func(b axRef) bool

	procListAllPids func(buf *int32, size int32) int32
	procPidPath     func(pid int32, buf *byte, size uint32) int32
)

// libraries は読み込むライブラリと、その関数。
var libraries = []struct {
	path      string
	functions map[string]any
}{
	{"/System/Library/Frameworks/ApplicationServices.framework/ApplicationServices", map[string]any{
		"AXIsProcessTrusted":             &axIsProcessTrusted,
		"AXUIElementCreateApplication":   &axUIElementCreateApplication,
		"AXUIElementCopyAttributeValue":  &axUIElementCopyAttributeValue,
		"AXUIElementPerformAction":       &axUIElementPerformAction,
		"AXUIElementSetMessagingTimeout": &axUIElementSetMessagingTimeout,
	}},
	{"/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", map[string]any{
		"CFRelease":                         &cfRelease,
		"CFEqual":                           &cfEqual,
		"CFGetTypeID":                       &cfGetTypeID,
		"CFStringGetTypeID":                 &cfStringGetTypeID,
		"CFArrayGetTypeID":                  &cfArrayGetTypeID,
		"CFBooleanGetTypeID":                &cfBooleanGetTypeID,
		"CFStringCreateWithCString":         &cfStringCreateWithCString,
		"CFStringGetLength":                 &cfStringGetLength,
		"CFStringGetMaximumSizeForEncoding": &cfStringGetMaximumSizeForEncoding,
		"CFStringGetCString":                &cfStringGetCString,
		"CFArrayGetCount":                   &cfArrayGetCount,
		"CFArrayGetValueAtIndex":            &cfArrayGetValueAtIndex,
		"CFBooleanGetValue":                 &cfBooleanGetValue,
	}},
	{"/usr/lib/libSystem.B.dylib", map[string]any{
		"proc_listallpids": &procListAllPids,
		"proc_pidpath":     &procPidPath,
	}},
}

// axLib は purego の axAPI。
type axLib struct{}

// New は OS の System を返す。
func New() System { return newMac(axLib{}) }

func (axLib) load() error {
	loadOnce.Do(func() {
		for _, lib := range libraries {
			handle, err := purego.Dlopen(lib.path, purego.RTLD_NOW|purego.RTLD_GLOBAL)
			if err != nil {
				loadErr = fmt.Errorf("load %s: %w", lib.path, err)
				return
			}
			for name, fn := range lib.functions {
				purego.RegisterLibFunc(fn, handle, name)
			}
		}
	})
	return loadErr
}

func (axLib) trusted() bool                     { return axIsProcessTrusted() }
func (axLib) createApplication(pid int32) axRef { return axUIElementCreateApplication(pid) }
func (axLib) setTimeout(element axRef, seconds float32) {
	axUIElementSetMessagingTimeout(element, seconds)
}
func (axLib) createString(s string) axRef {
	return cfStringCreateWithCString(0, s, cfStringEncodingUTF8)
}
func (axLib) copyAttribute(element, name axRef) (axRef, int32) {
	var value axRef
	code := axUIElementCopyAttributeValue(element, name, &value)
	return value, code
}
func (axLib) perform(element, action axRef) int32 { return axUIElementPerformAction(element, action) }
func (axLib) isString(ref axRef) bool             { return cfGetTypeID(ref) == cfStringGetTypeID() }
func (axLib) isArray(ref axRef) bool              { return cfGetTypeID(ref) == cfArrayGetTypeID() }
func (axLib) isBoolean(ref axRef) bool            { return cfGetTypeID(ref) == cfBooleanGetTypeID() }
func (axLib) stringSize(s axRef) int {
	return cfStringGetMaximumSizeForEncoding(cfStringGetLength(s), cfStringEncodingUTF8) + 1
}
func (axLib) stringBytes(s axRef, buf []byte) bool {
	return cfStringGetCString(s, &buf[0], len(buf), cfStringEncodingUTF8)
}
func (axLib) arrayCount(a axRef) int         { return cfArrayGetCount(a) }
func (axLib) arrayItem(a axRef, i int) axRef { return cfArrayGetValueAtIndex(a, i) }
func (axLib) booleanValue(b axRef) bool      { return cfBooleanGetValue(b) }
func (axLib) equal(a, b axRef) bool          { return cfEqual(a, b) }
func (axLib) release(ref axRef)              { cfRelease(ref) }
func (axLib) listPids(buf []int32) int       { return int(procListAllPids(&buf[0], int32(len(buf)*4))) }
func (axLib) pidPath(pid int32, buf []byte) int {
	return int(procPidPath(pid, &buf[0], uint32(len(buf))))
}
