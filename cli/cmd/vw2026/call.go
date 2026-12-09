package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/edition"
	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/spool"
)

// maxStdinBytes は、call が標準入力から読み取る引数の上限。要求の上限（空白を除いた後の大きさ）より大きく設定する
// （整形した JSON の字下げと改行の分）。終了しない入力によってメモリを使い尽くさないための上限。
const maxStdinBytes = 16 * spool.MaxRequestBytes

// utf8BOM は、UTF-8 の BOM（U+FEFF を UTF-8 で表したもの）。
var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

type callCmd struct {
	Tool    string  `arg:"" help:"Tool to call (\"${cmd} tools\" lists them)."`
	Args    string  `arg:"" optional:"" name:"args" help:"Arguments as a JSON object, or - to read them from the standard input."`
	Raw     bool    `env:"${prefix}CALL_RAW" negatable:"" help:"Print the whole response (ok, result, error, and detail)."`
	Timeout timeout `env:"${prefix}CALL_TIMEOUT" default:"30" placeholder:"SECONDS" help:"How long to wait for the response (default ${default})."`
	Session string  `env:"${prefix}SESSION" placeholder:"ID" help:"Session to call in (\"${cmd} session start\" prints it)."`
}

func (callCmd) Help() string {
	return edition.Expand(`
Call calls one tool of the bridge and prints its result. "${cmd} tools"
lists the tools; docs/plugin/tools.md describes them. Call passes the name to
the plug-in as it is and reserves no names of its own. A name of the form
<provider>.<name> calls a tool of another plug-in (a provider) that "${cmd}
install" installed in the folder <provider> and that describes its tools in
cli-tools.json, in the same way (docs/plugin/interop.md). Such a tool returns
{"return":...,"out":{...}}:

	${cmd} call --session ID my-plugin.import_ifc '{"ifc":"/Users/me/house.ifc"}'

The arguments are a JSON object. "-" reads them from the standard input.
Without them, the tool is called with no arguments. Call does not check the
arguments against the tool; the plug-in does. Call only refuses a request
that the plug-in would not read: the whole request (the tool, the arguments
and the session, with the spaces and line breaks outside the JSON strings
removed) over 1 MiB, or nested deeper than 64. It exits with 2 for it, before
it looks at the bridge. It reads at most 16 MiB of the standard input. The
standard input is UTF-8; call skips the UTF-8 byte order marks at its start.

	${cmd} call layers '{"include_sheets":false}'
	echo '{"layer":"1F"}' | ${cmd} call layer_objects -

In Windows PowerShell 5.1, pass the arguments through the standard input when
a value has a space or a double quote: 5.1 does not quote such a value right
when it passes it to a program, so call gets the arguments split. 5.1 pipes
text in the encoding of $OutputEncoding (ASCII by default, which turns other
characters into "?") and may add a byte order mark and a line break; call
reads past both. It reads what a program prints in the encoding of
[Console]::OutputEncoding. Set both to UTF-8 first when a value or a result
is not ASCII:

	$OutputEncoding = [Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
	'{"layer":"1F Plan"}' | ${cmd} call layer_objects -

On success, call prints the result of the tool. With --raw it prints the
whole response. Either is one line of JSON: call removes the spaces and line
breaks that the plug-in may have written, and keeps the strings and numbers as
they are. When the tool fails, call writes its code and reason to the
standard error and exits with 22 for wrong usage (invalid_request,
unknown_tool, or invalid_args) or 21 for any other failure (internal). If the
tool tells why it failed in a form for programs (the detail, a JSON object;
docs/plugin/tools.md describes it for each tool), call prints the detail;
otherwise it prints nothing. Branch on the detail, not on the reason. With
--raw, call prints the whole response, which carries the code and the detail
(docs/protocol.md). The codes that
mean the tool did not run are not tool failures: call exits with 3 for no_wait
and 23 for occupied, no_session, and busy, as described below, and prints nothing to the
standard output even with --raw. A failure with a missing or unknown code is
a malformed response, so call exits with 1 for it. So does a response file
that is not a valid response object (not JSON, or JSON of the wrong shape);
call removes it without waiting for --timeout. If call cannot write the
result of a tool that succeeded (a full disk, for example), it exits with 1
even though the tool ran. When the tool failed, call keeps its exit code even
if it cannot write the detail.

When the bridge is not running, call exits with 5 and writes the spool it
looked at to the standard error, so that a ${cmd} run from outside the folder
of the plug-in (see "${cmd} --help") can be told from a stopped Vectorworks.

When --timeout runs out, call stops waiting, withdraws the request, and
exits with 3: the tool did not run. If the plug-in had already taken the
request, call checks once whether its response has come, and exits with 4 at
once if it has not: the tool may have run. A no_wait response also means
that the tool did not run, so call exits with 3 for it, not with 21 or 22.

An interrupt while waiting (Ctrl-C, SIGINT, or SIGTERM) withdraws the request
in the same way: call exits with 3 if the tool did not run, and with 4 if the
plug-in had taken the request and its response had not come. A second
interrupt ends call at once. A call that is killed while waiting leaves a
request that will not run either, but cannot tell whether the tool had run.

While waiting, call also checks the lock of the bridge once a second. If it
finds the lock released twice in a row (Vectorworks quit or crashed), it
withdraws the request in the same way without waiting for --timeout: it exits
with 5 if the tool did not run, and with 4 if the plug-in had taken the
request: the tool may have run. A single release is not taken as a stop, so
that another Vectorworks can take over the spool.

A tool that changes the drawing or Vectorworks (kind write or app, such as
quit; see "${cmd} tools") runs only in a session (see "${cmd} help session").
Called outside its session, it exits with 23: the tool did not run. So it does
when another session occupies the bridge, when the session it calls in has
ended, and when there is no session at all. A tool that only reads (kind read,
such as ping) runs for every call, except while Vectorworks is quitting or
shows a modal dialog of its own (below).

While Vectorworks is quitting (after "call quit", while it asks whether to save
the drawings), the plug-in refuses every tool, ping and the tools of kind read
included, with busy, and call exits with 23: the tool did not run. Only the
list of tools ("${cmd} tools") and "session start" and "session end" still
answer, and a tool the plug-in does not have still exits with 22.

The same holds while Vectorworks shows a modal dialog of its own
(Preferences, a prompt to save, a font substitution while a drawing opens, a
dialog of another plug-in, and so on): every tool exits with 23, quit included,
until the dialog closes. Read the dialog and press its button with
"${cmd} dialog list" and "${cmd} dialog press".

A tool may take long (saving or closing a large drawing) or wait for the user
(a tool that shows a dialog, such as save to a folder where Vectorworks cannot
make its backup folder). If --timeout runs out
after the plug-in took the request, call exits with 4 while the tool goes on;
check what happened with another tool (such as documents) rather than calling
it again. To wait longer, give a longer --timeout when you call such a tool.
While such a tool runs, the plug-in answers no other call: those calls wait and
run after it returns, or exit with 3 when their --timeout runs out. On Windows,
once the tool shows a dialog, the plug-in refuses with busy every other call,
both those waiting and those that come, until the dialog closes, and call exits
with 23: the tool did not run.

For busy, in either case, the reason is on the standard error. Call again later;
call does not retry by itself.
`)
}

func (c *callCmd) run(e *env) int {
	var payload json.RawMessage
	if c.Args != "" {
		text := c.Args
		if text == "-" {
			// 読み取るのは maxStdinBytes まで（終了しない入力を渡されても読み取り続けない）。大きすぎるか否かは、
			// 空白を除いた要求で下の検証が判定する（整形した JSON は、空白を除けば上限に収まることがあるため）。
			data, err := io.ReadAll(io.LimitReader(e.stdin, maxStdinBytes+1))
			if err != nil {
				fmt.Fprintf(e.stderr, edition.Command+": read stdin: %v\n", err)
				return exitFailure
			}
			if len(data) > maxStdinBytes {
				fmt.Fprintf(e.stderr, edition.Command+": %v (the standard input is over %d bytes)\n",
					spool.ErrRequestTooLarge, maxStdinBytes)
				return exitUsage
			}
			// 先頭の UTF-8 の BOM は、連続する限り読み飛ばす。Windows PowerShell 5.1 は外部のプログラムへパイプで
			// 渡す文字列に BOM を付けることがあり、JSON は BOM を許さないため（#194）。$OutputEncoding を BOM 付きの
			// UTF-8 にすると BOM が 2 つ付く（#202）。引数の JSON の先頭に BOM が現れる正当な場合は無い。
			// 入力の符号化の扱いであり、引数の内容は解釈しない。
			for bytes.HasPrefix(data, utf8BOM) {
				data = data[len(utf8BOM):]
			}
			text = string(data)
		}
		// 内容はツールごとに解釈しない（プラグイン側の責務）。オブジェクトであることのみを
		// 検証する。値は RawMessage のまま受け取り、数値に変換しない（float64 に収まらない
		// 1e400 のような正しい JSON もプラグインへ渡し、プラグインが引数の誤りとして拒否する）。
		// JSON として読めない場合は、オブジェクトでない場合と区別し、誤りの位置を示す（引用符が失われた
		// 引数などの原因に気付けるように）。
		var probe map[string]json.RawMessage
		err := json.Unmarshal([]byte(text), &probe)
		if syntax := (*json.SyntaxError)(nil); errors.As(err, &syntax) {
			fmt.Fprintf(e.stderr, edition.Command+": args is not valid JSON (at byte %d: %v)\n", syntax.Offset, err)
			return exitUsage
		}
		if err != nil || probe == nil {
			fmt.Fprint(e.stderr, edition.Command+": args must be a JSON object\n")
			return exitUsage
		}
		payload = json.RawMessage(strings.TrimSpace(text))
	}
	// プラグインが読み取らない要求（大きすぎる・入れ子が深すぎる）は、ブリッジを確認する前に使用方法の誤りとする
	// （Call も同じ検証で拒否するが、ブリッジが停止していると 5 が先に返り、引数を修正すべきことが判別できないため）。
	if _, err := spool.EncodeRequest(c.Tool, payload, c.Session); err != nil {
		fmt.Fprintf(e.stderr, edition.Command+": %v\n", err)
		return codeFor(err)
	}

	bridge := open(e)
	if bridge == nil {
		return exitFailure
	}
	if !bridge.Running {
		return failed(e, bridge, spool.ErrNotRunning)
	}
	// 中断（SIGINT・SIGTERM）は、期限と同じ手順で要求を取り下げる（実行されたかもしれないか否かを終了コードで
	// 示すため）。取り下げは待機しないが、スプールの操作（削除・ロックの調査・応答の読み取り）が停止した場合にも
	// 利用者が打ち切れるように、最初の中断で通知を解除し、2 回目の中断は既定の扱い（直ちに終了する）とする。
	ctx, stop := e.interrupts()
	defer stop()
	go func() {
		<-ctx.Done()
		stop()
	}()
	response, err := bridge.CallContext(ctx, c.Tool, payload, c.Session, c.Timeout.duration())
	if err != nil {
		return failed(e, bridge, err)
	}
	code := exitOK
	switch {
	case c.Raw:
		code = emit(e, response)
	case response.OK:
		code = emitRaw(e, response.Result)
	case len(response.Detail) > 0:
		// 呼び出し元が失敗の原因を機械的に読み取れるように（docs/protocol.md「応答」の detail）。
		code = emitRaw(e, response.Detail)
	}
	// ツールが失敗した場合は、出力（detail）を書き込めなくてもツールの終了コードを保持する
	// （呼び出し元が再試行するかを決定する手がかりであるため。書き込めなかったことは標準エラーに
	// 書き込んである）。
	if !response.OK {
		fmt.Fprintf(e.stderr, edition.Command+": %s: %s: %s\n", c.Tool, response.Code, response.Error)
		return toolCodeFor(response.Code)
	}
	// 成功したにもかかわらず結果を書き込めなければ、その失敗で終了する（空や途中までの出力を
	// 正しいものとして扱わせない）。
	return code
}

// failed は err を標準エラーに書き込み、終了コードを返す。停止していると応答する場合（5）は、
// 導出したスプールの場所を添える。フォルダの外で実行した vw2026 は Vectorworks が実行中でも
// 停止していると応答するため、場所の取り違えと区別できるように
// （docs/protocol.md「スプールの場所」）。
func failed(e *env, bridge *spool.Bridge, err error) int {
	code := codeFor(err)
	if code == exitDown {
		return notRunning(e, bridge, err)
	}
	fmt.Fprintf(e.stderr, edition.Command+": %v\n", err)
	return code
}

// notRunning は、ブリッジが停止していること（err）を、全てのコマンドで同一の文言で標準エラーに書き込み、5 を
// 返す。利用者が次に行うこと（Vectorworks の起動）と、導出したスプールの場所を添える。
func notRunning(e *env, bridge *spool.Bridge, err error) int {
	fmt.Fprintf(e.stderr, edition.Command+": %v (start Vectorworks with the plug-in, for example with `"+
		edition.Command+" launch`; spool: %s)\n", err, bridge.Dir)
	return exitDown
}

// toolCodeFor はツールの失敗の code を終了コードに変換する。
func toolCodeFor(code string) int {
	switch code {
	case spool.CodeInvalidRequest, spool.CodeUnknownTool, spool.CodeInvalidArgs:
		return exitToolUsage
	case spool.CodeInternal:
		return exitToolFailure
	default:
		// spool が新しい code を通すようになり、ここを修正し忘れた場合は、壊れた応答と同様に扱う。
		return exitFailure
	}
}

func codeFor(err error) int {
	switch {
	case errors.Is(err, spool.ErrNotRunning):
		return exitDown
	case errors.Is(err, spool.ErrTimeout), errors.Is(err, spool.ErrNoWait), errors.Is(err, spool.ErrInterrupted):
		return exitTimeout
	case errors.Is(err, spool.ErrNoResponse):
		return exitNoResponse
	case errors.Is(err, spool.ErrBusy), errors.Is(err, spool.ErrOccupied), errors.Is(err, spool.ErrNoSession):
		return exitBusy
	case errors.Is(err, spool.ErrRequestTooLarge), errors.Is(err, spool.ErrRequestTooDeep):
		return exitUsage
	default:
		return exitFailure
	}
}

// callReserved は予約ツール（@tools・@session_start・@session_end）を引数なしで呼び出し、結果を
// 出力する。出力・終了コードは call と同一。call は名前をそのまま渡すため call @tools なども
// 通るが、呼び出し元が予約ツールの名前を綴る必要がないように、それぞれの
// コマンド（tools・session start・session end）を設ける。
func callReserved(e *env, tool, session string, wait timeout) int {
	c := callCmd{Tool: tool, Session: session, Timeout: wait}
	return c.run(e)
}
