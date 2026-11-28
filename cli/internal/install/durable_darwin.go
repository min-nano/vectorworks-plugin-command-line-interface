package install

import (
	"os"
	"syscall"
)

// fsyncEntry は、展開したファイルを fsync する（F_FULLFSYNC はしない。その後の記録とディレクトリの F_FULLFSYNC が
// 装置のキャッシュから一括して書き出す。durable.go）。File.Sync と同じく、割り込まれれば（EINTR）再試行する
// （Go のランタイムのシグナルでも割り込まれうるため）。
func fsyncEntry(file *os.File) error {
	fd := int(file.Fd())
	return retryInterrupted(func() error { return syscall.Fsync(fd) })
}
