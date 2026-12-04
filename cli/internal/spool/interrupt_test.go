package spool_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/fakeplugin"
	. "github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/spool"
)

// 待機を中断されたら（SIGINT・SIGTERM）、期限の前でも、期限の場合と同じ手順で待機を中止する。要求を
// 受け取られる前ならば要求を削除して ErrInterrupted（実行されない）とし、待機標識も残さない。
func TestCallContextWithdrawsWhenInterrupted(t *testing.T) {
	dir, _ := fakeplugin.NewHeldDir(t)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)
	start := time.Now()
	_, err := Open(dir).CallContext(ctx, "ping", nil, "", time.Minute)
	if !errors.Is(err, ErrInterrupted) || errors.Is(err, ErrNoResponse) {
		t.Fatalf("want ErrInterrupted, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("waited for the deadline: %s", elapsed)
	}
	assertNoFiles(t, dir, RequestSuffix)
	assertNoFiles(t, dir, WaitSuffix)
}

// 中断された時点で要求が受け取られていれば、期限の場合と同じく猶予の間のみ応答を待機する。届けばその応答を
// 返し、届かなければ ErrNoResponse（実行されたかもしれない）とする。猶予の間の待機は中断に依らない。
func TestCallContextWaitsForATakenRequest(t *testing.T) {
	for _, answered := range []bool{true, false} {
		t.Run(map[bool]string{true: "answered", false: "silent"}[answered], func(t *testing.T) {
			dir, _ := fakeplugin.NewHeldDir(t)
			taken := takeRequest(t, dir)
			ctx, cancel := context.WithCancel(context.Background())
			go func() {
				id := <-taken
				cancel()
				if !answered {
					return
				}
				// 待機を中止した（.wait を削除した）後に応答し、猶予の分岐を必ず通過させる。
				for exists(filepath.Join(dir, id+WaitSuffix)) {
					time.Sleep(10 * time.Millisecond)
				}
				_ = WriteAtomically(filepath.Join(dir, id+ResponseSuffix), []byte(`{"ok":true,"result":{"late":1}}`))
			}()
			response, err := WithTakenGrace(Open(dir), 2*time.Second).CallContext(ctx, "ping", nil, "", time.Minute)
			switch {
			case answered && (err != nil || string(response.Result) != `{"late":1}`):
				t.Fatalf("want the late response, got %+v %v", response, err)
			case !answered && (!errors.Is(err, ErrNoResponse) || !strings.Contains(err.Error(), "interrupted")):
				t.Fatalf("want ErrNoResponse after the interrupt, got %v", err)
			}
			assertNoFiles(t, dir, WaitSuffix)
		})
	}
}

// 既に中断されていれば、要求を配置しない。
func TestCallContextDoesNotSendWhenAlreadyInterrupted(t *testing.T) {
	dir, _ := fakeplugin.NewHeldDir(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Open(dir).CallContext(ctx, "ping", nil, "", time.Minute); !errors.Is(err, ErrInterrupted) {
		t.Fatalf("want ErrInterrupted, got %v", err)
	}
	assertNoFiles(t, dir, RequestSuffix)
	assertNoFiles(t, dir, WaitSuffix)
}
