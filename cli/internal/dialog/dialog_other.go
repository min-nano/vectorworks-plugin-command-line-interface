//go:build !windows && !darwin

package dialog

// unsupported は、ダイアログを扱えない OS（Linux など。プラグインは mac と Windows のみ）の System。
type unsupported struct{}

// New は OS の System を返す。
func New() System { return unsupported{} }

func (unsupported) Find() (int, error)                      { return 0, ErrUnsupported }
func (unsupported) Dialogs(int) ([]Window, []Dialog, error) { return nil, nil, ErrUnsupported }
func (unsupported) CanPress(int) error                      { return ErrUnsupported }
func (unsupported) Press(Window, int) error                 { return ErrUnsupported }
func (unsupported) Gone(Window) (bool, error)               { return false, ErrUnsupported }
