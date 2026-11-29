package main

import (
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/edition"
	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/fakeplugin"
	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/spool"
)

// 待機の上限は 0 から time.Duration で表現できる秒数までの有限の数値のみを受け付け、それ以外（負・NaN・無限大・
// 大きすぎる値・数値でないもの）は、指定でも環境変数でも使用方法の誤り（2）とする（time.Duration に変換すると負になり、
// 直ちに待機を終了するため）。全てのコマンドが同じ型を使用する。
func TestTimeoutMustBeInRange(t *testing.T) {
	commands := []struct {
		args []string
		env  string
	}{
		{[]string{"call", "ping"}, edition.EnvPrefix + "CALL_TIMEOUT"},
		{[]string{"tools"}, edition.EnvPrefix + "TOOLS_TIMEOUT"},
		{[]string{"session", "start"}, edition.EnvPrefix + "SESSION_TIMEOUT"},
		{[]string{"session", "end", "--session", "x"}, edition.EnvPrefix + "SESSION_TIMEOUT"},
	}
	for _, command := range commands {
		for _, value := range []string{"-1", "NaN", "inf", "1e10", "9223372037", "soon"} {
			r := invoke(t, opts{}, append(append([]string{}, command.args...), "--timeout", value)...)
			if r.code != exitUsage || r.stdout != "" || !strings.Contains(r.stderr, "--timeout") {
				t.Errorf("%v --timeout %s: %+v", command.args, value, r)
			}
			r = invoke(t, opts{vars: map[string]string{command.env: value}}, command.args...)
			if r.code != exitUsage || r.stdout != "" {
				t.Errorf("%v with %s=%s: %+v", command.args, command.env, value, r)
			}
		}
		// 範囲の両端は受け付ける（ブリッジが存在しないため 5 で終了する）。
		for _, value := range []string{"0", "9223372036"} {
			if r := invoke(t, opts{}, append(append([]string{}, command.args...), "--timeout", value)...); r.code != exitDown {
				t.Errorf("%v --timeout %s: %+v", command.args, value, r)
			}
		}
	}
}

// answerRaw は、ロックを取得したスプール dir に配置された要求を 1 つ受け取り、text をそのまま応答として書き込む
// （擬似プラグインは空白を除いた JSON のみを書き込むため、空白や改行を含む応答を再現する）。
func answerRaw(t *testing.T, dir, text string) {
	t.Helper()
	done := make(chan struct{})
	t.Cleanup(func() { <-done })
	go func() {
		defer close(done)
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			requests, _ := filepath.Glob(filepath.Join(dir, "*"+spool.RequestSuffix))
			if len(requests) == 0 || os.Remove(requests[0]) != nil {
				continue
			}
			id := strings.TrimSuffix(filepath.Base(requests[0]), spool.RequestSuffix)
			_ = spool.WriteAtomically(filepath.Join(dir, id+spool.ResponseSuffix), []byte(text))
			return
		}
	}()
}

// 応答に空白や改行が含まれていても、出力は 1 行の JSON とする。文字列の < > & と数値の表記は、--raw の有無に
// 依らずそのまま出力する。
func TestCallPrintsOneLine(t *testing.T) {
	response := "{\"ok\": true,\n \"result\": {\n  \"text\": \"x<y&z>\",\n  \"n\": 1.50\n }\n}"
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"call", "x"}, `{"text":"x<y&z>","n":1.50}` + "\n"},
		{[]string{"call", "x", "--raw"}, `{"ok":true,"result":{"text":"x<y&z>","n":1.50}}` + "\n"},
	} {
		dir, _ := fakeplugin.NewHeldDir(t)
		answerRaw(t, dir, response)
		if r := invoke(t, opts{dir: dir}, c.args...); r.code != exitOK || r.stdout != c.want {
			t.Errorf("%v: %+v", c.args, r)
		}
	}
}

// infiniteReader は終了しない標準入力（yes | vw2026 call x - のような誤り）。
type infiniteReader struct{}

func (infiniteReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = ' '
	}
	return len(p), nil
}

// プラグインが読み取らない要求（大きすぎる・入れ子が深すぎる）は、ブリッジを確認する前に使用方法の誤り（2）とし、
// 要求を配置しない。終了しない標準入力も、上限を超えた時点で読み取りを終了して 2 とする。
func TestCallRefusesUnreadableRequests(t *testing.T) {
	deep := strings.Repeat(`{"a":`, spool.MaxNestingDepth) + "1" + strings.Repeat("}", spool.MaxNestingDepth)
	large := `{"a":"` + strings.Repeat("x", spool.MaxRequestBytes) + `"}`
	for _, c := range []struct {
		name  string
		args  []string
		stdin io.Reader
		want  string
	}{
		{"deep", []string{"call", "x", deep}, nil, "nested too deeply"},
		{"large", []string{"call", "x", large}, nil, "too large"},
		{"large stdin", []string{"call", "x", "-"}, strings.NewReader(large), "too large"},
		{"endless stdin", []string{"call", "x", "-"}, infiniteReader{}, "too large"},
	} {
		// ブリッジが存在しなくても 5 ではなく 2 とする（引数を修正すべきことが判別できるように）。
		if r := invoke(t, opts{stdin: c.stdin}, c.args...); r.code != exitUsage || r.stdout != "" ||
			!strings.Contains(r.stderr, c.want) {
			t.Errorf("%s without the bridge: code %d, stderr %q", c.name, r.code, r.stderr)
		}
	}
	// 大きすぎるか否かは空白を除いた要求で判定する（整形した JSON は、元の大きさが上限を超えても空白を除けば収まる）。
	// ブリッジが存在しないため 5 で終了する（2 ではない）。
	pretty := "{\n" + strings.Repeat(" ", spool.MaxRequestBytes) + "\"a\": 1\n}"
	for _, args := range [][]string{{"call", "x", pretty}, {"call", "x", "-"}} {
		if r := invoke(t, opts{stdin: strings.NewReader(pretty)}, args...); r.code != exitDown {
			t.Errorf("pretty %v: code %d, stderr %q", args[2] == "-", r.code, r.stderr)
		}
	}
	dir, _ := fakeplugin.NewHeldDir(t)
	if r := invoke(t, opts{dir: dir}, "call", "x", deep); r.code != exitUsage {
		t.Errorf("deep with the bridge: code %d, stderr %q", r.code, r.stderr)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() != spool.LockFile {
			t.Errorf("left %s in the spool", entry.Name())
		}
	}
}

// 出力を JSON にできなければ（emit が NaN を受け取った・emitRaw が JSON でないものを受け取った）、標準出力に何も
// 書き込まずに失敗（1）とする（呼び出し元に不正な 1 行を渡さない）。
func TestEmitRefusesWhatIsNotJSON(t *testing.T) {
	for name, write := range map[string]func(e *env) int{
		"emit":    func(e *env) int { return emit(e, math.NaN()) },
		"emitRaw": func(e *env) int { return emitRaw(e, []byte(`{"a":`)) },
	} {
		var stdout, stderr strings.Builder
		e := &env{stdout: &stdout, stderr: &stderr}
		if code := write(e); code != exitFailure || stdout.Len() != 0 ||
			!strings.Contains(stderr.String(), "encode output") {
			t.Errorf("%s: code %d, stdout %q, stderr %q", name, code, stdout.String(), stderr.String())
		}
	}
}
