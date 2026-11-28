//go:build !windows

package install

import (
	"io/fs"
	"syscall"
	"testing"
)

// Sync を受け付けない（EINVAL・ENOTSUP・EOPNOTSUPP・ENOSYS）ファイルシステムでは、ファイルとディレクトリの Sync を
// 成功とみなす（install と uninstall が通らなくならないように）。他の誤りは誤りのまま。
func TestUnsupportedDirectorySync(t *testing.T) {
	for _, c := range []struct {
		err     error
		ignored bool
	}{
		{syscall.EINVAL, true},
		{syscall.ENOTSUP, true},
		{syscall.EOPNOTSUPP, true},
		{syscall.ENOSYS, true},
		{&fs.PathError{Op: "sync", Path: "/x", Err: syscall.EINVAL}, true},
		{syscall.EIO, false},
	} {
		if got := ignoreUnsupported(c.err); (got == nil) != c.ignored {
			t.Errorf("%v: %v", c.err, got)
		}
	}
	if ignoreUnsupported(nil) != nil {
		t.Error("nil should stay nil")
	}
}

// システムコールがシグナルに割り込まれた（EINTR）間は再試行し、その他の結果をそのまま返す。
func TestRetryInterrupted(t *testing.T) {
	calls := 0
	err := retryInterrupted(func() error {
		calls++
		if calls < 3 {
			return syscall.EINTR
		}
		return syscall.EIO
	})
	if err != syscall.EIO || calls != 3 {
		t.Fatalf("%v after %d calls", err, calls)
	}
	if err := retryInterrupted(func() error { return nil }); err != nil {
		t.Fatal(err)
	}
}
