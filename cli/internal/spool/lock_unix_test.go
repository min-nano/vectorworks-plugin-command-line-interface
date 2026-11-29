//go:build !windows

package spool_test

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/fakeplugin"
	. "github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/spool"
)

// ロックが FIFO・リンクであれば、開いて待機せずに、調査できないという誤りを返す。Open は停止していると判定し、
// 理由を Reason に記載する（FIFO を O_NONBLOCK なしで開くと、書き込み側を待機して status も call も停止する）。
func TestLockThatIsNotARegularFile(t *testing.T) {
	for _, kind := range []string{"fifo", "link"} {
		t.Run(kind, func(t *testing.T) {
			dir := fakeplugin.NewDir(t)
			lock := filepath.Join(dir, LockFile)
			switch kind {
			case "fifo":
				if err := syscall.Mkfifo(lock, 0o600); err != nil {
					t.Skip("cannot make a FIFO:", err)
				}
			case "link":
				target := filepath.Join(t.TempDir(), "real.lock")
				if err := os.WriteFile(target, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, lock); err != nil {
					t.Fatal(err)
				}
			}
			done := make(chan *Bridge, 1)
			go func() { done <- Open(dir) }()
			select {
			case bridge := <-done:
				if bridge.Running || !strings.HasPrefix(bridge.Reason, "cannot check the lock:") {
					t.Fatalf("%+v", bridge)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("Open waited on the lock")
			}
			if held, err := LockHeld(dir); held || err == nil {
				t.Fatal(held, err)
			}
		})
	}
}
