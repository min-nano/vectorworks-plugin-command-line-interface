// Package dialog は、Vectorworks が表示しているモーダルのダイアログを、プラグインを介さずに OS の
// 呼び出しで読み取り、呼び出し元が指定したボタンを押す（vw2026 dialog。docs/design.md「本番環境で
// 常駐させる前提」）。
//
// 根拠は SDK リファレンスの Findings「Dialogs from Other Processes」（#302）のみとする。
//
//   - スプールを通さない（ダイアログの最中は、mac ではブリッジが応答しない）。占有も通らない
//     （プラグインに照合する機会が無く、CLI に排他を追加すると CLI のプリミティブ性に反する）。
//   - 押すのは最上位のモーダルのダイアログのみ（重なったダイアログの下を押すと、mac は上が違う
//     コードで閉じ、Windows は下で押したボタンが後で効く）。
//   - 押した後は、ダイアログが閉じた（不可視になった・無くなった）ことを確認してから成功とする（無効な
//     ボタンを押しても OS は成功を返すため）。
//   - 閉じるボタン（mac の AXCloseButton・Windows の SC_CLOSE）は押さない（開発元不明のプラグインの
//     ダイアログでは Vectorworks の終了にあたる）。
//   - 待機・再試行はしない（押した後に閉じるまでの確認のみ。CLI のプリミティブ性）。
//
// OS ごとの System は ax.go（mac）・win32.go（Windows）にあり、手順（選ぶ・押す・確認する）はここにある
// ため、擬似の System でテストできる。OS の関数の呼び出しは dialog_darwin.go・dialog_windows.go にのみ置き、
// 分岐を持たせない（判断は全て擬似の呼び出しで全ての OS のテストが検証し、関数の呼び出しは mac と
// Windows のテストが実際のダイアログで検証する）。
package dialog

import (
	"errors"
	"fmt"
	"time"
)

// 失敗の種類。呼び出し元（vw2026 dialog）が終了コードに対応させる。
var (
	// ErrNotRunning は Vectorworks のプロセスが見つからない。
	ErrNotRunning = errors.New("vectorworks is not running")
	// ErrBusy は Vectorworks が問い合わせに応答しない（メインスレッドが処理の最中）。ダイアログが
	// 無いことを意味しない。
	ErrBusy = errors.New("vectorworks does not answer (it is busy)")
	// ErrNotPermitted は OS の権限が無い（mac のアクセシビリティの許可・Windows の整合性レベル）。
	ErrNotPermitted = errors.New("not permitted")
	// ErrUnsupported はこの OS では扱えない。
	ErrUnsupported = errors.New("dialogs are not supported on this OS")
	// ErrNoDialog は押せるダイアログが無い。何も押していない。
	ErrNoDialog = errors.New("no dialog to press")
	// ErrNoButton は指定に一致するボタンが無い（2 つ以上一致する場合も）。何も押していない。
	ErrNoButton = errors.New("no such button")
	// ErrDisabled は指定したボタンが無効。何も押していない。
	ErrDisabled = errors.New("the button is disabled")
)

// Button はダイアログのボタン。
type Button struct {
	Title string `json:"title"`
	// ID は Windows のボタンの子窓の ID（mac には無い）。意味はダイアログの種類で異なる（閉じる確認の
	// 6 はキャンセル、読み取り専用の確認の 6 はいいえ）ので、ID のみで押さない。
	ID *int `json:"id,omitempty"`
	// Identifier は mac の AXIdentifier（NSAlert の action-button-N。Vectorworks 独自の窓には無い）。
	Identifier string `json:"identifier,omitempty"`
	// Default は既定のボタン（mac の AXDefaultButton・Windows の DM_GETDEFID）。
	Default bool `json:"default"`
	// Cancel は取りやめのボタン（mac の AXCancelButton・Windows の ID が IDCANCEL（2）のもの）。
	Cancel  bool `json:"cancel"`
	Enabled bool `json:"enabled"`
}

// Dialog はモーダルのダイアログ。
type Dialog struct {
	Title string `json:"title"`
	// Text はダイアログの文言（mac の AXStaticText・Windows の Static の子窓）を、空のものを除いて
	// 並べたもの。
	Text    []string `json:"text"`
	Buttons []Button `json:"buttons"`
	// Pressable は押せるダイアログか（最上位で、有効であるもの）。
	Pressable bool `json:"pressable"`
}

// List は dialog list の結果。
type List struct {
	PID     int      `json:"pid"`
	Dialogs []Dialog `json:"dialogs"`
}

// Window は System が返すダイアログの窓（OS ごとの値）。
type Window any

// System は OS の呼び出し。
type System interface {
	// Find は Vectorworks のプロセス ID を返す。無ければ ErrNotRunning。
	Find() (int, error)
	// Dialogs は pid のモーダルのダイアログを上から順に返す（windows と dialogs は同じ長さで、同じ
	// 順）。ボタンの無い窓（進み具合など）は含めない。読み取れなければ ErrBusy・ErrNotPermitted。
	Dialogs(pid int) (windows []Window, dialogs []Dialog, err error)
	// CanPress は pid のダイアログを押せるか（Windows は整合性レベル。読めても押せないことがある）。
	CanPress(pid int) error
	// Press は窓の button 番目（Dialog.Buttons の順）のボタンを押す。
	Press(window Window, button int) error
	// Gone は窓が閉じた（無くなった・不可視になった）か。応答が無ければ ErrBusy。
	Gone(window Window) (bool, error)
}

// Read は Vectorworks のダイアログを読み取る。
func Read(sys System) (List, error) {
	pid, err := sys.Find()
	if err != nil {
		return List{}, err
	}
	_, dialogs, err := sys.Dialogs(pid)
	if err != nil {
		return List{PID: pid}, err
	}
	if dialogs == nil {
		dialogs = []Dialog{}
	}
	return List{PID: pid, Dialogs: dialogs}, nil
}

// Selector は押すボタンの指定。いずれか 1 つのみを指定する。
type Selector struct {
	Title   string
	ID      *int
	Default bool
	Cancel  bool
}

// Valid は指定が 1 つのみか。
func (s Selector) Valid() bool {
	n := 0
	for _, set := range []bool{s.Title != "", s.ID != nil, s.Default, s.Cancel} {
		if set {
			n++
		}
	}
	return n == 1
}

func (s Selector) matches(b Button) bool {
	switch {
	case s.Title != "":
		return b.Title == s.Title
	case s.ID != nil:
		return b.ID != nil && *b.ID == *s.ID
	case s.Default:
		return b.Default
	default:
		return b.Cancel
	}
}

// Pressed は dialog press の結果。
type Pressed struct {
	PID    int    `json:"pid"`
	Dialog Dialog `json:"dialog"`
	Button Button `json:"button"`
	// Closed は押した後に、ダイアログが閉じたことを確認できたか。偽ならば押したが閉じたかは不明
	// （無効なボタンへの押下も OS は成功を返す。Vectorworks が処理の最中で応答しないこともある）。
	Closed bool `json:"closed"`
	// Unchecked は、閉じたかの確認が応答の無いこと以外の理由で失敗した場合の理由（Closed は偽）。
	Unchecked string `json:"unchecked,omitempty"`
}

// Clock は待機に使用する時刻と休止（テストが差し替える）。
type Clock struct {
	Now   func() time.Time
	Sleep func(time.Duration)
}

// pollInterval は押した後に閉じたかを確認する間隔。
const pollInterval = 50 * time.Millisecond

// Press は最上位のダイアログの、sel に一致するボタンを押し、閉じるまで最長 wait の間確認する。
// 押す前に失敗したら（ErrNoDialog・ErrNoButton・ErrDisabled・ErrNotPermitted など）何も押していない。
// 押した後は、閉じたか否かを Pressed.Closed で返す（押したことは取り消せないため、失敗にしない）。
func Press(sys System, sel Selector, wait time.Duration, clock Clock) (Pressed, error) {
	// 指定が無い（または 2 つ以上の）Selector は、いずれかのボタンに一致させずに拒否する。
	if !sel.Valid() {
		return Pressed{}, fmt.Errorf("%w: give exactly one of a title, an ID, default, or cancel", ErrNoButton)
	}
	pid, err := sys.Find()
	if err != nil {
		return Pressed{}, err
	}
	windows, dialogs, err := sys.Dialogs(pid)
	if err != nil {
		return Pressed{PID: pid}, err
	}
	if len(dialogs) == 0 || !dialogs[0].Pressable {
		return Pressed{PID: pid}, ErrNoDialog
	}
	top := dialogs[0]
	index := -1
	for i, b := range top.Buttons {
		if sel.matches(b) {
			if index >= 0 {
				return Pressed{PID: pid, Dialog: top}, fmt.Errorf("%w: more than one button matches", ErrNoButton)
			}
			index = i
		}
	}
	if index < 0 {
		return Pressed{PID: pid, Dialog: top}, ErrNoButton
	}
	button := top.Buttons[index]
	if !button.Enabled {
		return Pressed{PID: pid, Dialog: top, Button: button}, ErrDisabled
	}
	if err := sys.CanPress(pid); err != nil {
		return Pressed{PID: pid, Dialog: top, Button: button}, err
	}
	result := Pressed{PID: pid, Dialog: top, Button: button}
	if err := sys.Press(windows[0], index); err != nil {
		return result, err
	}
	deadline := clock.Now().Add(wait)
	for {
		gone, err := sys.Gone(windows[0])
		if err == nil && gone {
			result.Closed = true
			return result, nil
		}
		// 失敗した場合は、Vectorworks が終了した（押したボタンが終了させた）ならば閉じたものとする
		// （mac は終了したプロセスへの問い合わせが ErrBusy になることがあるため、ErrBusy も含める）。
		// 動作していれば、ErrBusy（応答が無い）の間は確認を続け（開発元不明のダイアログは閉じるまで
		// 10 秒を要した）、それ以外は確認できなかった理由を返す。
		if err != nil {
			if now, findErr := sys.Find(); errors.Is(findErr, ErrNotRunning) || findErr == nil && now != pid {
				result.Closed = true
				return result, nil
			}
			if !errors.Is(err, ErrBusy) {
				result.Unchecked = err.Error()
				return result, nil
			}
		}
		if !clock.Now().Before(deadline) {
			return result, nil
		}
		clock.Sleep(pollInterval)
	}
}
