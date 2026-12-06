//go:build !windows

package launch

import "errors"

// startWMI は Windows でのみ使用する（Start が OS を確認してから呼び出す）。
func startWMI([]string) error {
	return errors.New("WMI is available only on Windows")
}
