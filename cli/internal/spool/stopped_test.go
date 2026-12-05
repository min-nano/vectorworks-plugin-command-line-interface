package spool_test

import (
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/fakeplugin"
	. "github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/spool"
)

// 待機する間に Vectorworks が終了したら（ロックが解放されたら）、期限を待たずに待機を中止する。要求が
// 受け取られる前ならば要求を削除して ErrNotRunning とし、要求と待機標識を残さない。
func TestCallStopsWaitingWhenTheBridgeStops(t *testing.T) {
	dir, release := fakeplugin.NewHeldDir(t)
	time.AfterFunc(100*time.Millisecond, release)
	start := time.Now()
	_, err := WithLockProbe(Open(dir), 20*time.Millisecond, nil).Call("ping", nil, "", time.Minute)
	if !errors.Is(err, ErrNotRunning) {
		t.Fatalf("want ErrNotRunning, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("waited for the deadline: %s", elapsed)
	}
	assertNoFiles(t, dir, RequestSuffix)
	assertNoFiles(t, dir, WaitSuffix)
}

// 要求が受け取られた後に終了したら、ErrNoResponse（実行されたかもしれない）とし、停止したことを示す。
func TestCallReportsATakenRequestWhenTheBridgeStops(t *testing.T) {
	dir, release := fakeplugin.NewHeldDir(t)
	taken := takeRequest(t, dir)
	go func() {
		<-taken
		release()
	}()
	_, err := WithLockProbe(Open(dir), 20*time.Millisecond, nil).Call("ping", nil, "", time.Minute)
	if !errors.Is(err, ErrNoResponse) || !strings.Contains(err.Error(), "stopped") {
		t.Fatalf("want ErrNoResponse for a stopped bridge, got %v", err)
	}
	assertNoFiles(t, dir, WaitSuffix)
}

// ロックが 1 度のみ解放されていても（他の Vectorworks が引き継ぐ間など）、待機を続ける。続けて解放されて
// いる場合のみ中止する。
func TestCallKeepsWaitingThroughABriefRelease(t *testing.T) {
	dir, _ := fakeplugin.NewHeldDir(t)
	// 確認の結果を、解放・取得の交互にする（続けて解放されていることは無い）。
	var checks atomic.Int64
	held := func() (bool, error) { return checks.Add(1)%2 == 0, nil }
	answerAfter(t, dir, `{"ok":true,"result":{}}`, func() bool { return checks.Load() >= 10 })
	response, err := WithLockProbe(Open(dir), 10*time.Millisecond, held).Call("ping", nil, "", time.Minute)
	if err != nil || !response.OK {
		t.Fatalf("want the response, got %+v %v", response, err)
	}
}

// 停止と判定した後にロックが再び取得されていても（他の Vectorworks が引き継いだなど）、要求は取り下げて
// あるので ErrNotRunning とする。
func TestCallReportsAStopEvenIfTheLockIsTakenAgain(t *testing.T) {
	dir, _ := fakeplugin.NewHeldDir(t)
	_, err := WithLockProbe(Open(dir), 10*time.Millisecond, func() (bool, error) { return false, nil }).
		Call("ping", nil, "", time.Minute)
	if !errors.Is(err, ErrNotRunning) {
		t.Fatalf("want ErrNotRunning, got %v", err)
	}
	assertNoFiles(t, dir, RequestSuffix)
	assertNoFiles(t, dir, WaitSuffix)
}

// answerAfter は要求を受け取り、ready が真になってから text を応答として書き込む。
func answerAfter(t *testing.T, dir, text string, ready func() bool) {
	t.Helper()
	taken := takeRequest(t, dir)
	go func() {
		var id string
		select {
		case id = <-taken:
		case <-t.Context().Done():
			return
		}
		for !ready() {
			select {
			case <-t.Context().Done():
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
		_ = WriteAtomically(filepath.Join(dir, id+ResponseSuffix), []byte(text))
	}()
}

// 確認できなかった回が間にあれば、解放を数え直す（動作している Vectorworks への要求を、確認の失敗で
// 取り下げない）。
func TestCallKeepsWaitingWhenTheLockCannotBeChecked(t *testing.T) {
	dir, _ := fakeplugin.NewHeldDir(t)
	var checks atomic.Int64
	// 解放と確認の失敗が交互に続く（確認の失敗を飛ばして数えると、続けて解放されていたことになる）。
	held := func() (bool, error) {
		if checks.Add(1)%2 == 0 {
			return false, errors.New("permission denied")
		}
		return false, nil
	}
	answerAfter(t, dir, `{"ok":true,"result":{}}`, func() bool { return checks.Load() >= 10 })
	response, err := WithLockProbe(Open(dir), 10*time.Millisecond, held).Call("ping", nil, "", time.Minute)
	if err != nil || !response.OK {
		t.Fatalf("want the response, got %+v %v", response, err)
	}
}
