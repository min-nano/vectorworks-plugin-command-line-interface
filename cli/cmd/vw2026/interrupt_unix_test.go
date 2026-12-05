//go:build !windows

package main

import (
	"syscall"
	"testing"
	"time"
)

// 本番環境の中断（notifyInterrupts）は、SIGINT と SIGTERM で終了し、その間はプロセスを終了させない。
// 通知を解除した後は、既定の扱いに戻る（2 回目の中断で直ちに終了する）ため、解除の後にはシグナルを送らない。
func TestNotifyInterruptsEndsOnSignals(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
		ctx, stop := notifyInterrupts()
		if err := syscall.Kill(syscall.Getpid(), sig); err != nil {
			stop()
			t.Fatal(err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
			t.Errorf("%v did not end the context", sig)
		}
		stop()
	}
}
