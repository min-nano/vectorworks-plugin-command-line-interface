package install

import (
	"os"
	"syscall"
)

// fsyncEntry は、展開したファイルを fsync する（F_FULLFSYNC はしない。展開の後に書き込む記録の F_FULLFSYNC が
// 装置のキャッシュから一括して書き出す。durable.go）。File.Sync と同じく、割り込まれれば（EINTR）再試行する
// （Go のランタイムのシグナルでも割り込まれうるため）。
func fsyncEntry(file *os.File) error {
	fd := int(file.Fd())
	return retryInterrupted(func() error { return syscall.Fsync(fd) })
}
