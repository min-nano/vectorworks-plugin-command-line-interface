//go:build windows

package launch

import "os/exec"

// detach は Windows では何もしない。Windows は Vectorworks を WMI で起動し（startWMI）、exec で起動する
// のは open の代替（テスト）のみであるため。
func detach(*exec.Cmd) {}
