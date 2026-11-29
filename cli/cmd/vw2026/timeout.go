package main

import (
	"fmt"
	"math"
	"strconv"
	"time"
)

// maxTimeoutSeconds は待機の上限の最大値（time.Duration で表現できる秒数）。
const maxTimeoutSeconds = math.MaxInt64 / int64(time.Second)

// timeout は待機の上限（秒）。call・tools・session start・session end が共有する（指定と環境変数の値の検証を
// 1 か所に集約する）。0 から maxTimeoutSeconds までの有限の数値のみを受け付け、範囲外であれば使用方法の誤りとする
// （負の値・NaN・無限大・大きすぎる値は time.Duration に変換すると負になり、直ちに待機を終了するため）。
type timeout float64

// UnmarshalText は指定・環境変数・既定値の文字列を解析する（kong は encoding.TextUnmarshaler の型をこれで解析する）。
func (t *timeout) UnmarshalText(text []byte) error {
	value, err := strconv.ParseFloat(string(text), 64)
	if err != nil {
		return fmt.Errorf("expected a number of seconds but got %q", text)
	}
	// NaN との比較は常に偽であるため、範囲の内側であることを検証する形で拒否する。
	if !(value >= 0 && value <= float64(maxTimeoutSeconds)) {
		return fmt.Errorf("expected seconds from 0 to %d but got %v", maxTimeoutSeconds, value)
	}
	*t = timeout(value)
	return nil
}

// duration は待機の上限を time.Duration に変換する。
func (t timeout) duration() time.Duration {
	return time.Duration(float64(t) * float64(time.Second))
}
