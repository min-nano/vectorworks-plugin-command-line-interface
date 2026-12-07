package dialog

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
)

// Vectorworks が動いていなければ ErrNotRunning（CI の計算機には Vectorworks が無い）。関数を読み込めることも
// 確認する。
func TestDarwinFindsNoVectorworks(t *testing.T) {
	if _, err := (darwinSystem{}).Find(); !errors.Is(err, ErrNotRunning) {
		t.Fatal(err)
	}
}

// 許可が無ければ ErrNotPermitted、あれば自身を読む。テストのプロセスは窓を持たず AX を実装しないため、
// 許可のある計算機（GitHub の mac のランナー）では notImplemented の失敗となる。窓を読めた場合は、
// モーダルのダイアログは無い。
func TestDarwinReadsOrReportsThePermission(t *testing.T) {
	_, dialogs, err := (darwinSystem{}).Dialogs(os.Getpid())
	notImplemented := err != nil && strings.Contains(err.Error(), fmt.Sprintf("AX error %d", axNotImplemented))
	if err != nil && !errors.Is(err, ErrNotPermitted) && !notImplemented {
		t.Fatal(err)
	}
	if err == nil && len(dialogs) != 0 {
		t.Fatalf("%+v", dialogs)
	}
}
