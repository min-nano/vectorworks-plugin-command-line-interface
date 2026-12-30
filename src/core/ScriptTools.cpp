#include "core/ScriptTools.h"

#include "core/Args.h"
#include "core/Files.h"

#include <algorithm>
#include <optional>
#include <utility>

namespace VwCli::core {

namespace {

// 包みの前半と後半（間に利用者のソースの base64 を挟む）。根拠は Findings「Script Execution」の
// 「呼び方: 包んで走らせる」。
//
// - 名前は _vw_ で始め、利用者のソースは新たなグローバル（__name__ のみ）で実行する（包みの名前と
//   衝突させない）。
// - 結果は json.dumps(ensure_ascii=True) で ASCII にする（例外の本文の対にならないサロゲートを
//   書き出す際に UnicodeEncodeError で包みが失敗しないように）。print は使用せず、差し替える前の
//   stdout の write へ書き出す（利用者が builtins.print を置換しても結果を返せるように）。
// - sys.stdin も空の StringIO にする（input() が入力を待機して停止せずに EOFError となるように）。
// - compile の失敗のみを kind syntax とし（ValueError はソースの NUL、MemoryError・
//   RecursionError は複雑すぎて解析できないソース）、実行の中で発生した SyntaxError
//   （exec・import の先）は kind error とする（行番号が利用者のソースのものではないため）。
// - SystemExit の値の int・str への変換と、例外の str() は、送出しても包みから抜けないように
//   捕捉する（抜けると包みの無い SystemExit と同じく Vectorworks が停止しうる。
//   Findings「Script Execution」）。変換と traceback の組み立てが例外を送出した場合は、得られた
//   部分のみを返す。int の派生型は int.__int__ で変換する。
// - SystemExit は Python の終了コードの規則（None は 0・整数はその値・他は本文を表示して 1）で
//   exit_code に変換する。
// - traceback は利用者のソースの枠（<script>）から始め、linecache に登録してソースの行も表示する。
// - vs は、各関数の前後で vs.FndError() を読み取る代理（_vw_proxy）に差し替えて実行する。vs.* の
//   失敗は例外にならず、Error Output にも行番号が無いため、失敗した行と関数の名前を記録する。
//   呼び出しの前と実行の最後の読み取りは、代理を通らない失敗（先に本物の vs を import した
//   モジュールなど）を、次に成功した呼び出しのものとしないため（行・名前は None で記録する）。
// - FndError は読み取るまで真のままで、読み取ると偽に戻る。スクリプト自身の vs.FndError() には、
//   記録の際に読み取った分も合わせて返す。
// - 代理は sys に保持して使い回す（スクリプトが import したモジュールは次の実行にも残り、その中の
//   vs も同じ代理を指すように）。実行の外では記録しない（active）。代理の中身は、実行の度に
//   設定し直す（スクリプトが reload や代入で本物の関数に戻すと、以後の失敗を記録できないため）。
// - 代理に差し替えられなければ、vs_errors_unavailable で知らせる（失敗が無い場合と区別する）。
// - 代理の関数の枠（_vw_call）は、例外の traceback では _vw_unframe、stderr では
//   stripWrapperFrames が除く。
constexpr std::string_view kWrapperHead =
    R"(import base64 as _vw_b64
import io as _vw_io
import json as _vw_json
import linecache as _vw_lc
import sys as _vw_sys
import traceback as _vw_tb
import types as _vw_types


def _vw_note(state, name):
    frame = _vw_sys._getframe(2) if name else None
    while frame is not None and frame.f_code.co_filename != '<script>':
        frame = frame.f_back
    key = (None if frame is None else frame.f_lineno, name)
    if key in state['errors'] or len(state['errors']) < 100:
        state['errors'][key] = state['errors'].get(key, 0) + 1
    else:
        state['truncated'] = True
    state['unread'] = True


def _vw_wrap(state, name, function, failed):
    def _vw_call(*args, **kwargs):
        if state['active'] and failed():
            _vw_note(state, None)
        try:
            return function(*args, **kwargs)
        finally:
            if state['active'] and failed():
                _vw_note(state, name)
    _vw_call.__name__ = _vw_call.__qualname__ = name
    _vw_call.__doc__ = getattr(function, '__doc__', None)
    return _vw_call


def _vw_proxy(real):
    proxy = getattr(_vw_sys, '_vw_cli_vs', None)
    if proxy is not None:
        vars(proxy[0]).update(proxy[3])
        return proxy
    failed = getattr(real, 'FndError', None)
    if failed is None:
        return None
    state = {'active': False, 'errors': {}, 'truncated': False, 'unread': False}

    def fnd_error():
        if state['active'] and failed():
            _vw_note(state, None)
        unread, state['unread'] = state['unread'], False
        return unread or failed()
    members = {'FndError': fnd_error}
    for name, value in vars(real).items():
        if name.startswith('__') or name == 'FndError':
            continue
        if callable(value) and not isinstance(value, type):
            value = _vw_wrap(state, name, value, failed)
        members[name] = value
    module = _vw_types.ModuleType('vs', real.__doc__)
    vars(module).update(members)
    _vw_sys._vw_cli_vs = proxy = (module, state, failed, members)
    return proxy


def _vw_unframe(error):
    seen, rest = set(), [error]
    while rest:
        e = rest.pop()
        if e is None or id(e) in seen:
            continue
        seen.add(id(e))
        kept, tb = [], e.__traceback__
        while tb is not None:
            if tb.tb_frame.f_code.co_name != '_vw_call':
                kept.append(tb)
            tb = tb.tb_next
        for tb, after in zip(kept, kept[1:] + [None]):
            tb.tb_next = after
        e.__traceback__ = kept[0] if kept else None
        rest += [e.__cause__, e.__context__]


def _vw_run(encoded):
    dumps = _vw_json.dumps
    out, err = _vw_io.StringIO(), _vw_io.StringIO()
    saved = (_vw_sys.stdout, _vw_sys.stderr, _vw_sys.stdin)
    result = {'kind': 'ok'}
    try:
        import vs as real
        proxy = _vw_proxy(real)
    except Exception:
        proxy = None
    if proxy is not None:
        module, state, failed, _ = proxy
        failed()
        state.update(active=True, errors={}, truncated=False, unread=False)
        _vw_sys.modules['vs'] = module
    _vw_sys.stdout, _vw_sys.stderr, _vw_sys.stdin = out, err, _vw_io.StringIO()
    try:
        source = _vw_b64.b64decode(encoded).decode('utf-8')
        _vw_lc.cache['<script>'] = (len(source), None, source.splitlines(True), '<script>')
        try:
            code = compile(source, '<script>', 'exec', dont_inherit=True)
        except (SyntaxError, ValueError, MemoryError, RecursionError) as e:
            result = {'kind': 'syntax', 'type': type(e).__name__,
                      'message': getattr(e, 'msg', None) or str(e),
                      'line': getattr(e, 'lineno', None), 'offset': getattr(e, 'offset', None)}
        else:
            try:
                exec(code, {'__name__': '__main__'})
            except SystemExit as e:
                try:
                    status = e.code
                    if status is None:
                        result = {'kind': 'exit', 'exit_code': 0, 'message': ''}
                    elif isinstance(status, int):
                        result = {'kind': 'exit', 'exit_code': int.__int__(status), 'message': ''}
                    else:
                        result = {'kind': 'exit', 'exit_code': 1, 'message': str(status)}
                except BaseException:
                    result = {'kind': 'exit', 'exit_code': 1, 'message': ''}
            except BaseException as e:
                try:
                    try:
                        _vw_unframe(e)
                    except BaseException:
                        pass
                    tb = e.__traceback__
                    while tb is not None and tb.tb_frame.f_code.co_filename != '<script>':
                        tb = tb.tb_next
                    line = None
                    frame = tb
                    while frame is not None:
                        if frame.tb_frame.f_code.co_filename == '<script>':
                            line = frame.tb_lineno
                        frame = frame.tb_next
                    result = {'kind': 'error', 'type': type(e).__name__, 'message': '',
                              'line': line, 'traceback': ''}
                    try:
                        result['message'] = str(e)
                    except BaseException:
                        pass
                    result['traceback'] = ''.join(_vw_tb.format_exception(type(e), e, tb))
                except BaseException:
                    if result.get('kind') != 'error':
                        result = {'kind': 'error', 'type': 'BaseException', 'message': '',
                                  'line': None, 'traceback': ''}
    finally:
        _vw_lc.cache.pop('<script>', None)
        _vw_sys.stdout, _vw_sys.stderr, _vw_sys.stdin = saved
        if proxy is not None:
            _vw_sys.modules['vs'] = real
            if failed():
                _vw_note(state, None)
            state['active'] = state['unread'] = False
    if proxy is None:
        result['vs_errors_unavailable'] = True
    elif state['errors']:
        result['vs_errors'] = [{'line': line, 'function': name, 'count': count}
                               for (line, name), count in state['errors'].items()]
        result['vs_errors_truncated'] = state['truncated']
    result['stdout'] = out.getvalue()
    result['stderr'] = err.getvalue()
    saved[0].write('\nVW2026_RUN_SCRIPT_RESULT ' + dumps(result, ensure_ascii=True) + '\n')


_vw_run(')";
constexpr std::string_view kWrapperTail = "')\n";

// 包みの _vw_run の呼び出し（最後の行）と、その中の exec、代理の関数の中の vs.* の呼び出しの印。
constexpr std::string_view kWrapperCall = "_vw_run('";
constexpr std::string_view kWrapperExec = "exec(code";
constexpr std::string_view kWrapperFunction = "return function(";
// 印が包みから無くなったらビルドを失敗させる（除く枠が黙って一致しなくなることを防ぐ）。
static_assert(kWrapperHead.find(kWrapperCall) != std::string_view::npos &&
                  kWrapperHead.find(kWrapperExec) != std::string_view::npos &&
                  kWrapperHead.find(kWrapperFunction) != std::string_view::npos,
              "stripWrapperFrames: the wrapper no longer contains the call, the exec, or the "
              "function");
// lineOf は印のある行の番号（1 から数える）。包みを書き換えても行番号を手で直さずに済むように、
// kWrapperHead から数える（コンパイル時に決まる）。
consteval std::size_t lineOf(std::string_view mark) {
	return 1 + static_cast<std::size_t>(std::count(
	               kWrapperHead.begin(), kWrapperHead.begin() + kWrapperHead.find(mark), '\n'));
}
constexpr std::size_t kWrapperCallLine = lineOf(kWrapperCall);
constexpr std::size_t kWrapperExecLine = lineOf(kWrapperExec);
constexpr std::size_t kWrapperFunctionLine = lineOf(kWrapperFunction);

// kMaxResultDepth は結果の JSON の入れ子の深さの上限（包みが書き出すのは、最も深い vs_errors の
// 要素でオブジェクト・配列・オブジェクトの 3 段）。
constexpr int kMaxResultDepth = 4;

// resultLine は、ロガーの stdout の内、kResultMarker で始まる最後の行の印より後方を返す。
// 無ければ空。利用者のソースが元の stdout（sys.__stdout__）に書き込んでも、包みは最後に
// 書き出すため最後の行を使用する。
std::optional<std::string_view> resultLine(std::string_view out) {
	for (std::size_t at = out.rfind(kResultMarker); at != std::string_view::npos;
	     at = at == 0 ? std::string_view::npos : out.rfind(kResultMarker, at - 1)) {
		if (at != 0 && out[at - 1] != '\n') {
			continue;
		}
		std::string_view rest = out.substr(at + kResultMarker.size());
		return rest.substr(0, rest.find('\n'));
	}
	return std::nullopt;
}

// stringField は result の key の文字列。文字列でなければ空の文字列。
std::string stringField(const Json &result, std::string_view key) {
	const Json *value = result.find(key);
	return value && value->isString() ? value->asString() : std::string();
}

// numberField は result の key の数（行・桁・終了コード）。数でなければ null。
Json numberField(const Json &result, std::string_view key) {
	const Json *value = result.find(key);
	return value && value->isNumber() ? *value : Json();
}

// putOutput は out に key の文字列を kMaxOutputBytes で切り詰めて設定し、切り詰めたら
// <key>_truncated を真で設定する。
void putOutput(Json &out, std::string_view key, std::string text) {
	bool truncated = truncateUtf8(text, kMaxOutputBytes);
	out.set(std::string(key), Json::string(std::move(text)));
	if (truncated) {
		out.set(std::string(key) + "_truncated", Json::boolean(true));
	}
}

// putVsErrors は、包みが記録した vs.* の失敗（vs_errors）があれば out に設定する。記録できない
// 状態で実行した場合は、失敗が無い場合と区別できるように vs_errors_unavailable を設定する。
void putVsErrors(Json &out, const Json &result) {
	const Json *unavailable = result.find("vs_errors_unavailable");
	if (unavailable != nullptr && *unavailable == Json::boolean(true)) {
		out.set("vs_errors_unavailable", Json::boolean(true));
	}
	const Json *errors = result.find("vs_errors");
	if (errors == nullptr || !errors->isArray()) {
		return;
	}
	out.set("vs_errors", *errors);
	const Json *truncated = result.find("vs_errors_truncated");
	if (truncated != nullptr && *truncated == Json::boolean(true)) {
		out.set("vs_errors_truncated", Json::boolean(true));
	}
}

// ErrorOutput は Error Output の状態。
struct ErrorOutput {
	bool exists = false;
	files::Stamped stamped;
};

ErrorOutput readErrorOutput(const std::string &path) {
	if (path.empty()) {
		return {};
	}
	// 切り詰めたことを判定するため、CRLF を LF にして長さが最大で半分になっても上限を超えるだけ
	// 読み取る（読み残しがあれば、正規化した後も上限より長くなり、putOutput が切り詰めて
	// _truncated を設定する）。
	std::optional<files::Stamped> stamped = files::readStamped(path, 2 * kMaxOutputBytes + 2);
	if (!stamped) {
		return {};
	}
	return {true, std::move(*stamped)};
}

// normalizeNewlines は CRLF を LF にする（Windows の ErrorOut.txt は CRLF。呼び出し元が OS で
// 区別せずに読み取れるように）。
std::string normalizeNewlines(std::string_view text) {
	std::string out;
	out.reserve(text.size());
	for (std::size_t i = 0; i < text.size(); ++i) {
		if (text[i] == '\r' && i + 1 < text.size() && text[i + 1] == '\n') {
			continue;
		}
		out.push_back(text[i]);
	}
	return out;
}

// UndoGuard は undo の記録を開き、いずれの経路で抜けても閉じる（要求 1 件で undo 1 つ。
// docs/plugin/bridge.md「ツールの一覧」）。close を呼び出さずに抜けたら（例外で抜けた場合も）、
// 破棄する際に閉じる。破棄する際は例外を送出しない。
class UndoGuard {
public:
	UndoGuard(ScriptEngine &engine, std::string_view name) : engine_(engine) {
		engine_.beginUndo(name);
	}
	UndoGuard(const UndoGuard &) = delete;
	UndoGuard &operator=(const UndoGuard &) = delete;
	~UndoGuard() {
		if (closed_) {
			return;
		}
		try {
			engine_.endUndo();
		} catch (...) {
			// 抜ける理由の例外を差し替えない。
			return;
		}
	}

	void close() {
		closed_ = true;
		engine_.endUndo();
	}

private:
	ScriptEngine &engine_;
	bool closed_ = false;
};

// Captured は前面にした図面で実行した結果。
struct Captured {
	EngineRun run;
	ErrorOutput before;
	ErrorOutput after;
};

// failureMessage は kind ごとの失敗の文言。
std::string failureMessage(const std::string &kind, const Json &result) {
	const Json line = numberField(result, "line");
	const std::string type = stringField(result, "type");
	const std::string message = stringField(result, "message");
	if (kind == "syntax") {
		std::string where;
		if (line.isNumber()) {
			where = line.numberText() + " 行目";
			if (const Json offset = numberField(result, "offset"); offset.isNumber()) {
				where += " " + offset.numberText() + " 桁";
			}
			where += ": ";
		}
		return "スクリプトに構文エラーがあります（" + where + type + ": " + message + "）";
	}
	if (kind == "error") {
		std::string where = line.isNumber() ? line.numberText() + " 行目: " : std::string();
		return "スクリプトが例外で停止しました（" + where + type + ": " + message + "）";
	}
	const Json code = numberField(result, "exit_code");
	std::string text = "スクリプトが sys.exit で終了コード " +
	                   (code.isNumber() ? code.numberText() : std::string("（不明）")) +
	                   " を返しました";
	return message.empty() ? text : text + "（" + message + "）";
}

}

std::string base64(std::string_view data) {
	static constexpr char kAlphabet[] =
	    "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
	std::string out;
	out.reserve((data.size() + 2) / 3 * 4);
	std::size_t i = 0;
	for (; i + 3 <= data.size(); i += 3) {
		auto bits = static_cast<std::uint32_t>(static_cast<unsigned char>(data[i])) << 16 |
		            static_cast<std::uint32_t>(static_cast<unsigned char>(data[i + 1])) << 8 |
		            static_cast<std::uint32_t>(static_cast<unsigned char>(data[i + 2]));
		out.push_back(kAlphabet[bits >> 18 & 0x3F]);
		out.push_back(kAlphabet[bits >> 12 & 0x3F]);
		out.push_back(kAlphabet[bits >> 6 & 0x3F]);
		out.push_back(kAlphabet[bits & 0x3F]);
	}
	std::size_t rest = data.size() - i;
	if (rest > 0) {
		auto bits = static_cast<std::uint32_t>(static_cast<unsigned char>(data[i])) << 16;
		if (rest == 2) {
			bits |= static_cast<std::uint32_t>(static_cast<unsigned char>(data[i + 1])) << 8;
		}
		out.push_back(kAlphabet[bits >> 18 & 0x3F]);
		out.push_back(kAlphabet[bits >> 12 & 0x3F]);
		out.push_back(rest == 2 ? kAlphabet[bits >> 6 & 0x3F] : '=');
		out.push_back('=');
	}
	return out;
}

std::string wrapScript(std::string_view source) {
	std::string encoded = base64(source);
	std::string out;
	out.reserve(kWrapperHead.size() + encoded.size() + kWrapperTail.size());
	out.append(kWrapperHead).append(encoded).append(kWrapperTail);
	return out;
}

namespace {

// removeLines は text から、行の先頭から始まる lines を全て除く。
std::string removeLines(std::string_view text, std::string_view lines) {
	std::string out;
	out.reserve(text.size());
	std::size_t from = 0;
	for (std::size_t at = text.find(lines); at != std::string_view::npos;
	     at = text.find(lines, at + 1)) {
		if (at < from || (at != 0 && text[at - 1] != '\n')) {
			continue;
		}
		out.append(text.substr(from, at - from));
		from = at + lines.size();
	}
	out.append(text.substr(from));
	return out;
}

}

std::string stripWrapperFrames(std::string_view text) {
	// 包みのモジュールは Vectorworks が "<string>" の名前で実行する。_vw_run の呼び出しは
	// kWrapperHead の最後の行、exec は _vw_run の中の行、_vw_call は代理の関数。
	const auto frame = [](std::size_t line, std::string_view name) {
		return "  File \"<string>\", line " + std::to_string(line) + ", in " + std::string(name) +
		       "\n";
	};
	return removeLines(
	    removeLines(text, frame(kWrapperCallLine, "<module>") + frame(kWrapperExecLine, "_vw_run")),
	    frame(kWrapperFunctionLine, "_vw_call"));
}

bool truncateUtf8(std::string &text, std::size_t max) {
	if (text.size() <= max) {
		return false;
	}
	std::size_t end = max;
	// 継続バイト（10xxxxxx）の位置で切ると文字の途中になるため、文字の先頭まで戻る。
	while (end > 0 && (static_cast<unsigned char>(text[end]) & 0xC0) == 0x80) {
		--end;
	}
	text.resize(end);
	return true;
}

Json runScript(const Json &args, Documents &docs, ScriptEngine &engine, ToolStatus &status) {
	// 1. 引数の形式。
	args::Reader reader(args, kRunScriptSpec.name, status);
	reader.onlyKnown({"document", "ref", "source"});
	DocumentSpec spec = readDocument(reader);
	const std::string &document = spec.path;
	std::string source = reader.requiredString("source");
	if (!reader.ok()) {
		return Json();
	}
	// 2〜3. 図面が存在しない・指定する図面。前面にしてから実行し、前面を戻す。undo の記録は前面の
	// 図面のもの（文書ごと）であるため、前面にした後に開き、前面を戻す前に閉じる。
	Captured captured;
	bool ran = inFront(docs, spec, kRunScriptSpec.name, "実行し", status, [&] {
		std::string errorOutputPath = engine.errorOutputPath();
		captured.before = readErrorOutput(errorOutputPath);
		UndoGuard undo(engine, kRunScriptUndoName);
		captured.run = engine.run(wrapScript(source));
		undo.close();
		captured.after = readErrorOutput(errorOutputPath);
	});
	if (!ran) {
		return Json();
	}
	const EngineRun &run = captured.run;
	// Error Output は成功では書き換わらず、以前の失敗の内容が残るため、前後で存在・更新時刻・内容の
	// いずれかが異なる場合のみ返す（Findings「Script Execution」の「VectorScript」）。
	const ErrorOutput &before = captured.before;
	const ErrorOutput &after = captured.after;
	std::optional<std::string> errorOutput;
	if (after.exists && (!before.exists || before.stamped.modified != after.stamped.modified ||
	                     before.stamped.data != after.stamped.data)) {
		errorOutput = normalizeNewlines(after.stamped.data);
	}

	std::optional<std::string_view> line = resultLine(run.out);
	std::optional<Json> result;
	if (line) {
		result = Json::parse(*line, kMaxResultDepth);
	}
	const Json *kindValue = result ? result->find("kind") : nullptr;
	std::string kind = kindValue && kindValue->isString() ? kindValue->asString() : std::string();
	if (!result || (kind != "ok" && kind != "syntax" && kind != "error" && kind != "exit")) {
		// 包みが結果を書き出さなかった（Python を実行できなかった）。ロガーの出力をそのまま返す。
		Json detail = Json::object({{"reason", Json::string(std::string(kScriptNotRun))},
		                            {"begin", Json::integer(run.begin)},
		                            {"run", Json::integer(run.run)}});
		putOutput(detail, "stdout", run.out);
		putOutput(detail, "stderr", run.err);
		if (errorOutput) {
			putOutput(detail, "error_output", *errorOutput);
		}
		args::fail(status, ErrorCode::Internal,
		           "Python を実行できませんでした（ScriptContext_Begin が " +
		               std::to_string(run.begin) + "、ScriptContext_RunEx が " +
		               std::to_string(run.run) + " を返し、包みの結果がありません）",
		           std::move(detail));
		return Json();
	}

	const Json &parsed = *result;
	const bool succeeded =
	    kind == "ok" || (kind == "exit" && numberField(parsed, "exit_code") == Json::integer(0));
	Json out = succeeded ? Json::object({{"document", Json::string(document)}})
	                     : Json::object({{"reason", Json::string(std::string(kScriptError))},
	                                     {"kind", Json::string(kind)}});
	if (!succeeded) {
		if (kind != "exit") {
			out.set("type", Json::string(stringField(parsed, "type")));
		}
		out.set("message", Json::string(stringField(parsed, "message")));
		if (kind == "exit") {
			out.set("exit_code", numberField(parsed, "exit_code"));
		} else {
			out.set("line", numberField(parsed, "line"));
		}
		if (kind == "syntax") {
			out.set("offset", numberField(parsed, "offset"));
		}
		if (kind == "error") {
			putOutput(out, "traceback", stringField(parsed, "traceback"));
		}
	}
	putOutput(out, "stdout", stringField(parsed, "stdout"));
	putOutput(out, "stderr", stripWrapperFrames(stringField(parsed, "stderr")));
	putVsErrors(out, parsed);
	if (errorOutput) {
		putOutput(out, "error_output", *errorOutput);
	}
	if (succeeded) {
		return out;
	}
	args::fail(status, ErrorCode::Internal, failureMessage(kind, parsed), std::move(out));
	return Json();
}

}
