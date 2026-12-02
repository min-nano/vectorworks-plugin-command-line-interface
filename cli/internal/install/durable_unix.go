//go:build !windows

package install

import (
	"errors"
	"os"
	"syscall"
)

// syncDirectory は dir の項目（作成・削除・名前の変更をしたもの）を永続化する（mac の File.Sync は
// F_FULLFSYNC。装置のキャッシュごと書き出すため、それ以前に書き込んだファイルのデータと項目も、この後の名前の
// 変更より先に永続化される）。ディレクトリの Sync を受け付けないファイルシステム（一部のネットワーク・FUSE の
// ボリュームなど）では、何もせずに成功とする（ignoreUnsupported）。
func syncDirectory(dir string) error {
	file, err := os.Open(dir)
	if err != nil {
		return err
	}
	err = file.Sync()
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	return ignoreUnsupported(err)
}

// ignoreUnsupported は、err が Sync を受け付けないことを示すならば（EINVAL・ENOTSUP・EOPNOTSUPP・ENOSYS）、
// 成功とする（ファイルとディレクトリの両方に使用する。そのファイルシステムでは電源断への備えを保証できないが、
// install と uninstall が成功しなくなるよりは良い）。
func ignoreUnsupported(err error) error {
	for _, unsupported := range []error{syscall.EINVAL, syscall.ENOTSUP, syscall.EOPNOTSUPP, syscall.ENOSYS} {
		if errors.Is(err, unsupported) {
			return nil
		}
	}
	return err
}

// retryInterrupted は、call がシグナルに割り込まれた（EINTR）間は再試行し、その他の結果を返す（File.Sync と同じ
// 扱い。システムコールを直接呼ぶ箇所で使用する）。
func retryInterrupted(call func() error) error {
	for {
		if err := call(); !errors.Is(err, syscall.EINTR) {
			return err
		}
	}
}
