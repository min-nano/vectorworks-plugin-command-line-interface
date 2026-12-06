package spool

import (
	"time"
)

// WithNewID は、b の Call が作成する要求の id を id に固定する。
func WithNewID(b *Bridge, id string) *Bridge {
	b.newID = func(time.Time) string { return id }
	return b
}

// WithAfterWithdraw は、b の Call が、受け取られた要求の応答を最後に確認する直前に f を呼び出すようにする。
func WithAfterWithdraw(b *Bridge, f func(id string)) *Bridge {
	b.afterWithdraw = f
	return b
}

// WithLockProbe は、b の Call が待機する間にロックを確認する間隔を interval にし、held が nil でなければ
// 確認の結果を held が返すようにする。
func WithLockProbe(b *Bridge, interval time.Duration, held func() (bool, error)) *Bridge {
	b.lockInterval = interval
	b.lockHeld = held
	return b
}

// DecodeResponse・CheckResponse は、応答を読み取る処理と検証（decodeResponse・checkResponse）を、
// ファイルを使用せずに呼び出させる。
var (
	DecodeResponse = decodeResponse
	CheckResponse  = checkResponse
)
