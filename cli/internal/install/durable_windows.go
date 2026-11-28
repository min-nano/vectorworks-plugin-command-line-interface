package install

import (
	"errors"
	"syscall"
)

// syncDirectory は何もしない（読み取りのみで開いたディレクトリのハンドルは FlushFileBuffers で拒否される。NTFS は
// メタデータをジャーナルに書き込むため、ファイルのデータを Sync してから名前を変更すれば足りる。durable.go）。
func syncDirectory(string) error {
	return nil
}

// ignoreUnsupported は、err が Sync を受け付けないことを示すならば（ERROR_INVALID_FUNCTION・ERROR_NOT_SUPPORTED。
// 一部のネットワークのリダイレクタ・RAM ディスクなど）、成功とする（durable_unix.go と同じ扱い）。
func ignoreUnsupported(err error) error {
	if errors.Is(err, errorInvalidFunction) || errors.Is(err, errorNotSupported) {
		return nil
	}
	return err
}

// Windows の誤りの番号（ERROR_INVALID_FUNCTION・ERROR_NOT_SUPPORTED）。
const (
	errorInvalidFunction = syscall.Errno(1)
	errorNotSupported    = syscall.Errno(50)
)
