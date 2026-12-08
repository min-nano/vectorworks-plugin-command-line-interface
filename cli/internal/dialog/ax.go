package dialog

import (
	"fmt"
	"strings"

	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/edition"
)

// mac の手順（Findings「Dialogs from Other Processes」の「CLI への帰結（mac）」）。アクセシビリティ（AX）の
// 呼び出しは axAPI（dialog_darwin.go が purego で実装する）にあり、判断はこのファイルにあるため、擬似の
// axAPI で全ての OS のテストが検証する。
//
//   - 許可は責任プロセス（通常は CLI を起動した端末・アプリ）について判定される。許可が無ければ AX は
//     全て apiDisabled を返すので、事前に AXIsProcessTrusted で判定する（画面は表示されない）。
//   - モーダルのダイアログは AXModal が真の窓（AXSubrole の AXDialog はパレットも名乗る）。ボタンの無い
//     窓（進み具合）は除く。AXWindows の先頭が最上位。
//   - cannotComplete（-25204）は Vectorworks のメインスレッドが処理の最中であることを表す（ダイアログの
//     最中は AX は応答する）。

// axRef は CoreFoundation の参照（CFTypeRef）。0 は値が無いことを表す。
type axRef = uintptr

// AX の結果（AXError）。
const (
	axSuccess          = 0
	axInvalidUIElement = -25202
	axCannotComplete   = -25204
	axAttrUnsupported  = -25205
	axAPIDisabled      = -25211
	axNoValue          = -25212

	// messagingTimeout は 1 回の問い合わせの上限（秒）。既定は約 1.5〜3 秒。
	messagingTimeout = float32(2)
	// maxDepth はボタンと文言を探索する子の深さの上限。
	maxDepth = 6
	// pidPathSize はプロセスの実行ファイルのパスの上限（PROC_PIDPATHINFO_MAXSIZE）。
	pidPathSize = 4096
)

// axAPI は AX・CoreFoundation・libproc の呼び出し。いずれも C の関数を 1 つずつ呼び出すのみとし、分岐を
// 持たない（判断は macSystem に置く）。
type axAPI interface {
	// load は関数を読み込む（失敗すれば以降の呼び出しをしない）。
	load() error
	trusted() bool
	createApplication(pid int32) axRef
	setTimeout(element axRef, seconds float32)
	// createString は UTF-8 の文字列の CFString（呼び出し元が保持する）。
	createString(s string) axRef
	copyAttribute(element, name axRef) (axRef, int32)
	perform(element, action axRef) int32
	isString(ref axRef) bool
	isArray(ref axRef) bool
	isBoolean(ref axRef) bool
	// stringSize は CFString を UTF-8 で書き込むために必要なバイト数（終端を含む）。
	stringSize(s axRef) int
	// stringBytes は CFString を終端付きの UTF-8 で buf に書き込む。収まらなければ偽。
	stringBytes(s axRef, buf []byte) bool
	arrayCount(a axRef) int
	arrayItem(a axRef, i int) axRef
	booleanValue(b axRef) bool
	equal(a, b axRef) bool
	release(ref axRef)
	// listPids は全てのプロセスの ID を buf に書き込み、その数を返す（0 以下は失敗）。
	listPids(buf []int32) int
	// pidPath はプロセスの実行ファイルのパスを buf に書き込み、その長さを返す（0 以下は失敗）。
	pidPath(pid int32, buf []byte) int
}

// macSystem は mac の System。
type macSystem struct {
	api axAPI
	// app は Vectorworks の実行ファイルのパスに含まれる部分（/Vectorworks 2026.app/Contents/MacOS/）。
	app string
	// names は属性と操作の名前の CFString（解放せずに保持する。名前は限られた数のみ）。
	names map[string]axRef
}

func newMac(api axAPI) *macSystem {
	return &macSystem{api: api, app: "/" + edition.Product + ".app/Contents/MacOS/", names: map[string]axRef{}}
}

func (m *macSystem) name(s string) axRef {
	if ref, ok := m.names[s]; ok {
		return ref
	}
	ref := m.api.createString(s)
	m.names[s] = ref
	return ref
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

func (m *macSystem) goString(s axRef) string {
	if s == 0 || !m.api.isString(s) {
		return ""
	}
	buf := make([]byte, m.api.stringSize(s))
	if !m.api.stringBytes(s, buf) {
		return ""
	}
	text, _, _ := strings.Cut(string(buf), "\x00")
	return text
}

// attr は属性の値（呼び出し元が解放する）。値が無い・対応しない属性は 0 で、失敗としない。
func (m *macSystem) attr(element axRef, name string) (axRef, error) {
	value, code := m.api.copyAttribute(element, m.name(name))
	switch code {
	case axSuccess:
		return value, nil
	case axNoValue, axAttrUnsupported:
		return 0, nil
	default:
		return 0, axError(code, name)
	}
}

func (m *macSystem) attrString(element axRef, name string) (string, error) {
	v, err := m.attr(element, name)
	if err != nil || v == 0 {
		return "", err
	}
	defer m.api.release(v)
	return m.goString(v), nil
}

func (m *macSystem) attrBool(element axRef, name string) (bool, error) {
	v, err := m.attr(element, name)
	if err != nil || v == 0 {
		return false, err
	}
	defer m.api.release(v)
	return m.api.isBoolean(v) && m.api.booleanValue(v), nil
}

// elements は配列の属性の要素。配列は解放せずに保持する（要素を押す対象として保持するため。CLI は
// 1 回の呼び出しで終了する）。配列でなければ要素は無い。
func (m *macSystem) elements(element axRef, name string) ([]axRef, error) {
	v, err := m.attr(element, name)
	if err != nil || v == 0 {
		return nil, err
	}
	if !m.api.isArray(v) {
		m.api.release(v)
		return nil, nil
	}
	out := make([]axRef, m.api.arrayCount(v))
	for i := range out {
		out[i] = m.api.arrayItem(v, i)
		// 待機の上限は要素ごとに設定され、取得した要素は既定（約 6 秒）のままなので、窓とボタンを
		// 含む全ての要素に、アプリの要素と同じ上限を設定する。
		m.api.setTimeout(out[i], messagingTimeout)
	}
	return out, nil
}

// Find は実行ファイルのパスが Vectorworks のアプリの中にあるプロセスを探索する。
func (m *macSystem) Find() (int, error) {
	if err := m.api.load(); err != nil {
		return 0, err
	}
	pids := make([]int32, 1024)
	n := m.api.listPids(pids)
	// 全てが収まらなかった可能性があれば、大きな領域で読み直す。
	for n >= len(pids) {
		pids = make([]int32, len(pids)*4)
		n = m.api.listPids(pids)
	}
	if n <= 0 {
		return 0, fmt.Errorf("list the processes")
	}
	var found []int
	buf := make([]byte, pidPathSize)
	for _, pid := range pids[:n] {
		if pid <= 0 {
			continue
		}
		size := m.api.pidPath(pid, buf)
		if size > 0 && strings.Contains(string(buf[:size]), m.app) {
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

// application は pid のアプリの AX の要素（解放しない）。許可が無ければ ErrNotPermitted。
func (m *macSystem) application(pid int) (axRef, error) {
	if err := m.api.load(); err != nil {
		return 0, err
	}
	if !m.api.trusted() {
		return 0, axError(axAPIDisabled, "")
	}
	app := m.api.createApplication(int32(pid))
	if app == 0 {
		return 0, fmt.Errorf("create the AX element of %d", pid)
	}
	m.api.setTimeout(app, messagingTimeout)
	return app, nil
}

// macWindow は押す対象の窓（窓とボタンの要素を保持する。プロセスの終了まで解放しない）。
type macWindow struct {
	window  axRef
	buttons []axRef
}

// windowControls は窓の制御ボタン（閉じる・最小化など）の AXSubrole。ボタンに含めない（閉じるボタンは
// 開発元不明のプラグインのダイアログでは終了にあたる）。
var windowControls = map[string]bool{
	"AXCloseButton": true, "AXMinimizeButton": true, "AXZoomButton": true, "AXFullScreenButton": true,
}

// collect は element の子孫のボタンと文言を、AXChildren の順に集める。
func (m *macSystem) collect(element axRef, depth int, texts *[]string, buttons *[]axRef) error {
	if depth > maxDepth {
		return nil
	}
	children, err := m.elements(element, "AXChildren")
	if err != nil {
		return err
	}
	for _, child := range children {
		role, err := m.attrString(child, "AXRole")
		if err != nil {
			return err
		}
		switch role {
		case "AXButton":
			subrole, err := m.attrString(child, "AXSubrole")
			if err != nil {
				return err
			}
			if !windowControls[subrole] {
				*buttons = append(*buttons, child)
			}
		case "AXStaticText":
			value, err := m.attrString(child, "AXValue")
			if err != nil {
				return err
			}
			if strings.TrimSpace(value) != "" {
				*texts = append(*texts, value)
			}
		default:
			if err := m.collect(child, depth+1, texts, buttons); err != nil {
				return err
			}
		}
	}
	return nil
}

// Dialogs は AXWindows のうち AXModal が真で、ボタンを持つ窓を配列の順に返す。
func (m *macSystem) Dialogs(pid int) ([]Window, []Dialog, error) {
	app, err := m.application(pid)
	if err != nil {
		return nil, nil, err
	}
	windows, err := m.elements(app, "AXWindows")
	if err != nil {
		return nil, nil, err
	}
	var out []Window
	var dialogs []Dialog
	for _, w := range windows {
		modal, err := m.attrBool(w, "AXModal")
		if err != nil {
			return nil, nil, err
		}
		if !modal {
			continue
		}
		var texts []string
		var buttons []axRef
		if err := m.collect(w, 0, &texts, &buttons); err != nil {
			return nil, nil, err
		}
		if len(buttons) == 0 {
			continue
		}
		d, err := m.dialog(w, texts, buttons, len(dialogs) == 0)
		if err != nil {
			return nil, nil, err
		}
		out = append(out, macWindow{window: w, buttons: buttons})
		dialogs = append(dialogs, d)
	}
	return out, dialogs, nil
}

// dialog は窓とボタンの属性を読み取る。
func (m *macSystem) dialog(w axRef, texts []string, buttons []axRef, top bool) (Dialog, error) {
	d := Dialog{Text: []string{}, Buttons: []Button{}, Pressable: top}
	if texts != nil {
		d.Text = texts
	}
	var err error
	if d.Title, err = m.attrString(w, "AXTitle"); err != nil {
		return Dialog{}, err
	}
	def, err := m.attr(w, "AXDefaultButton")
	if err != nil {
		return Dialog{}, err
	}
	if def != 0 {
		defer m.api.release(def)
	}
	cancel, err := m.attr(w, "AXCancelButton")
	if err != nil {
		return Dialog{}, err
	}
	if cancel != 0 {
		defer m.api.release(cancel)
	}
	for _, b := range buttons {
		button := Button{
			Default: def != 0 && m.api.equal(def, b), Cancel: cancel != 0 && m.api.equal(cancel, b),
		}
		if button.Title, err = m.attrString(b, "AXTitle"); err != nil {
			return Dialog{}, err
		}
		if button.Identifier, err = m.attrString(b, "AXIdentifier"); err != nil {
			return Dialog{}, err
		}
		if button.Enabled, err = m.attrBool(b, "AXEnabled"); err != nil {
			return Dialog{}, err
		}
		d.Buttons = append(d.Buttons, button)
	}
	return d, nil
}

// CanPress は、読み取れれば押せる（mac の許可は読み取りと押下で同じ）。
func (*macSystem) CanPress(int) error { return nil }

// Press は AXPress を実行する（Vectorworks を前面にしない）。cannotComplete は押したものとする（押した
// 結果、Vectorworks が処理を始めると応答が遅れる。閉じたかは Gone で確認する）。
func (m *macSystem) Press(window Window, button int) error {
	target := window.(macWindow)
	code := m.api.perform(target.buttons[button], m.name("AXPress"))
	if code != axSuccess && code != axCannotComplete {
		return axError(code, "AXPress")
	}
	return nil
}

// Gone は窓の AXRole を問い合わせ、invalidUIElement ならば閉じたとする（cannotComplete は ErrBusy。
// 閉じたかは不明）。
func (m *macSystem) Gone(window Window) (bool, error) {
	value, code := m.api.copyAttribute(window.(macWindow).window, m.name("AXRole"))
	switch code {
	case axSuccess:
		m.api.release(value)
		return false, nil
	case axInvalidUIElement:
		return true, nil
	default:
		return false, axError(code, "AXRole")
	}
}
