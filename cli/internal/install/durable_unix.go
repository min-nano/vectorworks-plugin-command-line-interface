//go:build !windows

package install

import (
	"errors"
	"os"
	"syscall"
)

// syncDirectory は dir の項目（作成・削除・名前の変更をしたもの）を永続化する。mac では fsync のみとする
// （F_FULLFSYNC はディレクトリごとに装置のキャッシュを書き出すため、展開したディレクトリの多い zip で時間を要する。
// 装置のキャッシュからの書き出しは記録の F_FULLFSYNC が行う。durable.go）。ディレクトリの Sync を受け付けないファイルシステム（一部のネットワーク・FUSE のボリュームなど）
// では、何もせずに成功とする（そこでは名前の変更の順序を保証できないが、install と uninstall が成功しなくなる
// よりは良い。ファイルのデータの Sync の失敗は従来通り失敗とする）。
func syncDirectory(dir string) error {
	file, err := os.Open(dir)
	if err != nil {
		return err
	}
	err = fsyncEntry(file)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	return ignoreUnsupported(err)
}

// ignoreUnsupported は、err がディレクトリの Sync を受け付けないことを示すならば（EINVAL・ENOTSUP・
// EOPNOTSUPP）、成功とする。
func ignoreUnsupported(err error) error {
	if errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.EOPNOTSUPP) {
		return nil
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
