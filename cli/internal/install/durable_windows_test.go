package install

import (
	"io/fs"
	"testing"
)

// Sync を受け付けない誤り（ERROR_INVALID_FUNCTION・ERROR_NOT_SUPPORTED）は成功とみなし、他の誤りは誤りのまま。
func TestUnsupportedSyncOnWindows(t *testing.T) {
	for _, c := range []struct {
		err     error
		ignored bool
	}{
		{errorInvalidFunction, true},
		{&fs.PathError{Op: "sync", Path: `C:\x`, Err: errorNotSupported}, true},
		{errInjected, false},
	} {
		if got := ignoreUnsupported(c.err); (got == nil) != c.ignored {
			t.Errorf("%v: %v", c.err, got)
		}
	}
}
