package spool

import (
	"time"
)

// WithNewID は、b の Call が作成する要求の id を id に固定する。
func WithNewID(b *Bridge, id string) *Bridge {
	b.newID = func(time.Time) string { return id }
	return b
}

// WithTakenGrace は、b の Call が、受け取られた要求の応答を待機する猶予を d にする。
func WithTakenGrace(b *Bridge, d time.Duration) *Bridge {
	b.takenGrace = d
	return b
}

// DecodeResponse・CheckResponse は、応答を読み取る処理と検証（decodeResponse・checkResponse）を、
// ファイルを使用せずに呼び出させる。
var (
	DecodeResponse = decodeResponse
	CheckResponse  = checkResponse
)
