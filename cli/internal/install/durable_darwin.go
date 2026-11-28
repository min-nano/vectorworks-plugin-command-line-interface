package install

import (
	"os"
	"syscall"
)

// fsyncEntry は、展開したファイルを fsync する（F_FULLFSYNC はしない。展開の後に書き込む記録の F_FULLFSYNC が
// 装置のキャッシュから一括して書き出す。durable.go）。
func fsyncEntry(file *os.File) error {
	return syscall.Fsync(int(file.Fd()))
}
