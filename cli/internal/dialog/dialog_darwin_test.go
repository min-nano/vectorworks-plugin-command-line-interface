package dialog

import (
	"errors"
	"os"
	"testing"
)

// Vectorworks が動いていなければ ErrNotRunning（CI の計算機には Vectorworks が無い）。関数を読み込めることも
// 確認する。
func TestDarwinFindsNoVectorworks(t *testing.T) {
	if _, err := (darwinSystem{}).Find(); !errors.Is(err, ErrNotRunning) {
		t.Fatal(err)
	}
}

// 許可が無ければ（CI の計算機）ErrNotPermitted、あれば自身の窓を読める（モーダルのダイアログは無い）。
func TestDarwinReadsOrReportsThePermission(t *testing.T) {
	_, dialogs, err := (darwinSystem{}).Dialogs(os.Getpid())
	if err != nil && !errors.Is(err, ErrNotPermitted) {
		t.Fatal(err)
	}
	if err == nil && len(dialogs) != 0 {
		t.Fatalf("%+v", dialogs)
	}
}
