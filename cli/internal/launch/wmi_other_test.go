//go:build !windows

package launch

import "testing"

// WMI は Windows のみにある（Start は他の OS では呼び出さない）。
func TestStartWMIIsWindowsOnly(t *testing.T) {
	if err := startWMI([]string{"vw"}); err == nil {
		t.Fatal("want an error")
	}
}
