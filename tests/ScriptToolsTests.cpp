#include "FakeDocuments.h"
#include "TestSupport.h"

#include "core/Files.h"
#include "core/ScriptTools.h"
#include "core/Serve.h"

#include <chrono>
#include <cstdint>
#include <filesystem>
#include <fstream>
#include <functional>
#include <stdexcept>
#include <string>
#include <string_view>
#include <vector>

// 任意の Python を実行するツール（run_script）の内 SDK に依存しない部分（docs/plugin/tools.md
// 「run_script」）。SDK の代わりに擬似 Documents と擬似 ScriptEngine を渡し、呼び出した順と結果の
// 形式を検証する。包みの Python そのものは CI で実行しない（Python
// の振る舞いは実機の確認で検証する。 docs/plugin/verification.md）。

using VwCli::core::ErrorCode;
using VwCli::core::Json;
using VwCli::core::ToolKind;
using VwCli::core::ToolStatus;
using VwCli::test::FakeDocuments;
using VwCli::test::must;
using VwCli::test::reasonOf;
using VwCli::test::TempDir;

namespace files = VwCli::core::files;

namespace {

// sample は 2 枚の図面: 前面の plan.vwx と、裏の other.vwx。
FakeDocuments sample() {
	FakeDocuments docs;
	docs.open = {{"/Users/me/plan.vwx", false, true, 11},
	             {"/Users/me/other.vwx", false, false, 22}};
	return docs;
}

// undoAction は undo の記録を開いたことを表す擬似 ScriptEngine の記録（名前は版から定まる）。
std::string undoAction() { return "undo " + std::string(VwCli::core::kRunScriptUndoName); }

// resultOut は包みが元の stdout へ書き出す結果の行（ロガーの stdout）。
std::string resultOut(std::string_view json) {
	return "\n" + std::string(VwCli::core::kResultMarker) + std::string(json) + "\n";
}

// FakeEngine は Python のエンジンと undo の記録を模倣し、呼び出した順を docs.calls に記録する
// （前面の切り替えと undo の記録・実行の順を 1 つの列で検証するため）。
class FakeEngine : public VwCli::core::ScriptEngine {
public:
	explicit FakeEngine(FakeDocuments &docs) : docs_(docs) {}

	VwCli::core::EngineRun output;
	bool runThrows = false;
	// undo の記録を閉じる呼び出しが例外を送出する。
	bool endUndoThrows = false;
	std::string errorPath;
	// 実行の間に呼び出す（Error Output を書き換える場合など）。
	std::function<void()> duringRun;
	// 最後に実行した包み。
	std::string wrapped;

	VwCli::core::EngineRun run(const std::string &source) override {
		docs_.calls.emplace_back("run");
		wrapped = source;
		if (duringRun) {
			duringRun();
		}
		if (runThrows) {
			throw std::runtime_error("no python");
		}
		return output;
	}
	void beginUndo(std::string_view name) override {
		docs_.calls.push_back("undo " + std::string(name));
	}
	void endUndo() override {
		docs_.calls.emplace_back("end undo");
		if (endUndoThrows) {
			throw std::logic_error("cannot end the undo event");
		}
	}
	std::string errorOutputPath() override { return errorPath; }

private:
	FakeDocuments &docs_;
};

Json args(std::string_view document, std::string_view source) {
	return Json::object({{"document", Json::string(std::string(document))},
	                     {"source", Json::string(std::string(source))}});
}

void writeText(const std::string &path, std::string_view text) {
	std::ofstream out(std::filesystem::path(std::u8string(path.begin(), path.end())),
	                  std::ios::binary | std::ios::trunc);
	out << text;
}

// touch は path の更新時刻を 1 秒進める（同じ内容のまま書き直された場合を、ファイルシステムの
// 時刻の分解能に依存せずに再現する）。
void touch(const std::string &path) {
	std::filesystem::path at(std::u8string(path.begin(), path.end()));
	std::filesystem::last_write_time(at, std::filesystem::last_write_time(at) +
	                                         std::chrono::seconds(1));
}

}

// run_script は占有の中でのみ呼び出せる Write（Read で登録すると占有なしで図面を変更できる）。
static_assert(VwCli::core::kRunScriptSpec.kind == ToolKind::Write);

TEST(RunScriptToolKind) {
	CHECK(VwCli::core::kRunScriptSpec.kind == ToolKind::Write);
	CHECK(must(VwCli::core::kRunScriptSpec.inputSchema).isObject());
}

TEST(Base64EncodesWithPadding) {
	CHECK_EQ(VwCli::core::base64(""), std::string());
	CHECK_EQ(VwCli::core::base64("f"), std::string("Zg=="));
	CHECK_EQ(VwCli::core::base64("fo"), std::string("Zm8="));
	CHECK_EQ(VwCli::core::base64("foo"), std::string("Zm9v"));
	CHECK_EQ(VwCli::core::base64("foobar"), std::string("Zm9vYmFy"));
	CHECK_EQ(VwCli::core::base64("\xff\xfe\n"), std::string("//4K"));
	CHECK_EQ(VwCli::core::base64("日本"), std::string("5pel5pys"));
}

TEST(WrapScriptEmbedsTheSourceAsBase64) {
	std::string source = "print('a')\nprint(\"b\\n\")\n'''";
	std::string wrapped = VwCli::core::wrapScript(source);
	CHECK(wrapped.find("_vw_run('" + VwCli::core::base64(source) + "')\n") != std::string::npos);
	// ソースはそのままでは含めない（引用符・改行で包みを壊さない）。
	CHECK(wrapped.find("print('a')") == std::string::npos);
	CHECK(wrapped.find(std::string(VwCli::core::kResultMarker)) != std::string::npos);
}

TEST(TruncateUtf8BacksOffToACharacterBoundary) {
	std::string text = "ab日本";
	CHECK(!VwCli::core::truncateUtf8(text, 8));
	CHECK_EQ(text, std::string("ab日本"));
	CHECK(VwCli::core::truncateUtf8(text, 7));
	CHECK_EQ(text, std::string("ab日"));
	text = "ab日本";
	CHECK(VwCli::core::truncateUtf8(text, 3));
	CHECK_EQ(text, std::string("ab"));
}

TEST(RunScriptUndoNameFollowsTheEdition) {
	// CLI のコマンド名（vw2026・vw2025）と揃える（docs/plugin/editions.md）。
	const std::string_view expected = std::string_view(VWCLI_EDITION) == "2025"
	                                      ? std::string_view("vw2025: run_script")
	                                      : std::string_view("vw2026: run_script");
	CHECK_EQ(VwCli::core::kRunScriptUndoName, expected);
}

// kWrapperFrames は Windows・Vectorworks 2026 の実機で vs.HMove(0, 1, 1) が stderr に書き込んだ
// 履歴の内、包みの枠の 2 行（#179。行番号は包みのモジュールの _vw_run の呼び出しと exec の行で、
// 包みを書き換えたらここも更新する）。
constexpr std::string_view kWrapperFrames =
    "  File \"<string>\", line 164, in <module>\n  File \"<string>\", line 107, in _vw_run\n";

TEST(StripWrapperFramesRemovesOnlyTheWrapperFrames) {
	using VwCli::core::stripWrapperFrames;
	const std::string user = "  File \"<script>\", line 4, in <module>\n    f()\n"
	                         "  File \"<script>\", line 3, in f\n    vs.HMove(0,1,1)\n"
	                         "  File \"<string>\", line 1, in <module>\n";
	CHECK_EQ(stripWrapperFrames(std::string(kWrapperFrames) + user), user);
	// 2 回書き込まれた場合は、いずれも除く。前後の利用者の出力は残す。
	CHECK_EQ(stripWrapperFrames("warn\n" + std::string(kWrapperFrames) + user +
	                            std::string(kWrapperFrames) + user + "end"),
	         "warn\n" + user + user + "end");
	CHECK_EQ(stripWrapperFrames(""), std::string());
	CHECK_EQ(stripWrapperFrames("warn\n"), std::string("warn\n"));
}

TEST(StripWrapperFramesRemovesTheFrameOfTheVsProxy) {
	// vs の代理の関数の枠は、利用者のソースの枠と Vectorworks の内部の枠の間に並ぶ。
	const std::string user = "  File \"<script>\", line 2, in <module>\n    vs.HMove(0,1,1)\n";
	const std::string inner = "  File \"<string>\", line 1, in <module>\n";
	CHECK_EQ(VwCli::core::stripWrapperFrames(std::string(kWrapperFrames) + user +
	                                         "  File \"<string>\", line 27, in _vw_call\n" + inner),
	         user + inner);
	const std::string other = "  File \"<string>\", line 28, in _vw_call\n";
	CHECK_EQ(VwCli::core::stripWrapperFrames(other), other);
}

TEST(StripWrapperFramesKeepsOtherFrames) {
	using VwCli::core::stripWrapperFrames;
	// 行の途中から始まるもの・片方の行のみ・行番号の異なるものは、包みの枠ではないため残す。
	const std::string midLine = "x" + std::string(kWrapperFrames);
	CHECK_EQ(stripWrapperFrames(midLine), midLine);
	const std::string callOnly = "  File \"<string>\", line 164, in <module>\n";
	CHECK_EQ(stripWrapperFrames(callOnly), callOnly);
	const std::string other =
	    "  File \"<string>\", line 165, in <module>\n  File \"<string>\", line 107, in _vw_run\n";
	CHECK_EQ(stripWrapperFrames(other), other);
}

TEST(RunScriptStripsWrapperFramesFromStderr) {
	FakeDocuments docs = sample();
	FakeEngine engine(docs);
	const std::string user = R"(  File \"<script>\", line 2, in <module>\n    vs.HMove(0,1,1)\n)"
	                         R"(  File \"<string>\", line 1, in <module>\n)";
	const std::string wrapper = R"(  File \"<string>\", line 164, in <module>\n)"
	                            R"(  File \"<string>\", line 107, in _vw_run\n)";
	engine.output.out =
	    resultOut(R"({"kind":"ok","stdout":"","stderr":")" + wrapper + user + R"("})");
	ToolStatus status;
	Json result = VwCli::core::runScript(args("/Users/me/plan.vwx", "import vs\nvs.HMove(0,1,1)"),
	                                     docs, engine, status);
	CHECK(status.code == ErrorCode::None);
	CHECK_EQ(result,
	         must(R"({"document":"/Users/me/plan.vwx","stdout":"","stderr":")" + user + R"("})"));
}

TEST(RunScriptRunsInTheNamedDocumentAndRestoresTheFront) {
	FakeDocuments docs = sample();
	FakeEngine engine(docs);
	engine.output.out = resultOut(R"({"kind":"ok","stdout":"1\n","stderr":"warn\n"})");
	ToolStatus status;
	Json result =
	    VwCli::core::runScript(args("/Users/me/other.vwx", "print(1)"), docs, engine, status);
	CHECK(status.code == ErrorCode::None);
	CHECK_EQ(result,
	         must(R"({"document":"/Users/me/other.vwx","stdout":"1\n","stderr":"warn\n"})"));
	// 前面にしてから undo の記録を開き、閉じてから前面を戻す。
	CHECK_EQ(docs.actions(),
	         (std::vector<std::string>{"switch 22", undoAction(), "run", "end undo", "switch 11"}));
	CHECK_EQ(engine.wrapped, VwCli::core::wrapScript("print(1)"));
}

TEST(RunScriptRunsInTheFrontDocumentWithoutSwitching) {
	FakeDocuments docs = sample();
	FakeEngine engine(docs);
	engine.output.out = resultOut(R"({"kind":"ok","stdout":"","stderr":""})");
	ToolStatus status;
	Json result = VwCli::core::runScript(args("/Users/me/plan.vwx", ""), docs, engine, status);
	CHECK(status.code == ErrorCode::None);
	CHECK_EQ(result, must(R"({"document":"/Users/me/plan.vwx","stdout":"","stderr":""})"));
	CHECK_EQ(docs.actions(), (std::vector<std::string>{undoAction(), "run", "end undo"}));
}

TEST(RunScriptRejectsBadArguments) {
	for (const char *bad :
	     {R"({})", R"({"document":"/Users/me/plan.vwx"})", R"({"source":"x = 1"})",
	      R"({"document":"/Users/me/plan.vwx","source":1})",
	      R"({"document":"/Users/me/plan.vwx","source":null})",
	      R"({"document":"/Users/me/plan.vwx","source":"","language":"vectorscript"})"}) {
		FakeDocuments docs = sample();
		FakeEngine engine(docs);
		ToolStatus status;
		VwCli::core::runScript(must(bad), docs, engine, status);
		CHECK(status.code == ErrorCode::InvalidArgs);
		CHECK(docs.calls.empty());
	}
}

TEST(RunScriptChecksTheDocumentBeforeRunning) {
	FakeDocuments none;
	FakeEngine engine(none);
	ToolStatus status;
	VwCli::core::runScript(args("/Users/me/plan.vwx", "print(1)"), none, engine, status);
	CHECK(status.code == ErrorCode::Internal);
	CHECK_EQ(reasonOf(status), std::string("no_document"));
	CHECK_EQ(none.actions(), std::vector<std::string>{});

	FakeDocuments docs = sample();
	FakeEngine other(docs);
	ToolStatus missing;
	VwCli::core::runScript(args("/Users/me/absent.vwx", "print(1)"), docs, other, missing);
	CHECK(missing.code == ErrorCode::InvalidArgs);
	CHECK_EQ(docs.actions(), std::vector<std::string>{});

	FakeDocuments twice = sample();
	twice.open[1].path = "/Users/me/plan.vwx";
	FakeEngine ambiguous(twice);
	ToolStatus both;
	VwCli::core::runScript(args("/Users/me/plan.vwx", "print(1)"), twice, ambiguous, both);
	CHECK(both.code == ErrorCode::Internal);
	CHECK_EQ(reasonOf(both), std::string("document_ambiguous"));
	CHECK_EQ(twice.actions(), std::vector<std::string>{});
}

TEST(RunScriptDoesNotRunWhenItCannotSwitch) {
	FakeDocuments docs = sample();
	docs.switchIgnored = true;
	FakeEngine engine(docs);
	ToolStatus status;
	VwCli::core::runScript(args("/Users/me/other.vwx", "print(1)"), docs, engine, status);
	CHECK(status.code == ErrorCode::Internal);
	CHECK_EQ(docs.count("run"), 0);
	CHECK_EQ(docs.actions(), (std::vector<std::string>{"switch 22", "switch 11"}));
}

TEST(RunScriptReturnsTheVsErrorsOfASuccess) {
	FakeDocuments docs = sample();
	FakeEngine engine(docs);
	engine.output.out =
	    resultOut(R"({"kind":"ok","vs_errors":[{"line":3,"function":"HMove","count":1},)"
		          R"({"line":null,"function":"Rect","count":2}],"vs_errors_truncated":false,)"
		          R"("stdout":"","stderr":""})");
	ToolStatus status;
	Json result = VwCli::core::runScript(args("/Users/me/plan.vwx", "f()"), docs, engine, status);
	CHECK(status.code == ErrorCode::None);
	CHECK_EQ(result, must(R"({"document":"/Users/me/plan.vwx","stdout":"","stderr":"",)"
	                      R"("vs_errors":[{"line":3,"function":"HMove","count":1},)"
	                      R"({"line":null,"function":"Rect","count":2}]})"));
}

TEST(RunScriptReportsThatVsErrorsAreUnavailable) {
	FakeDocuments docs = sample();
	FakeEngine engine(docs);
	engine.output.out =
	    resultOut(R"({"kind":"ok","vs_errors_unavailable":true,"stdout":"","stderr":""})");
	ToolStatus status;
	Json result = VwCli::core::runScript(args("/Users/me/plan.vwx", "f()"), docs, engine, status);
	CHECK_EQ(result, must(R"({"document":"/Users/me/plan.vwx","stdout":"","stderr":"",)"
	                      R"("vs_errors_unavailable":true})"));
}

TEST(RunScriptReturnsTheVsErrorsOfAFailure) {
	FakeDocuments docs = sample();
	FakeEngine engine(docs);
	engine.output.out = resultOut(R"({"kind":"exit","exit_code":3,"message":"",)"
	                              R"("vs_errors":[{"line":1,"function":"Rect","count":1}],)"
	                              R"("vs_errors_truncated":true,"stdout":"","stderr":""})");
	ToolStatus status;
	VwCli::core::runScript(args("/Users/me/plan.vwx", "f()"), docs, engine, status);
	CHECK(status.code == ErrorCode::Internal);
	CHECK_EQ(status.detail, must(R"({"reason":"script_error","kind":"exit","message":"",)"
	                             R"("exit_code":3,"stdout":"","stderr":"",)"
	                             R"("vs_errors":[{"line":1,"function":"Rect","count":1}],)"
	                             R"("vs_errors_truncated":true})"));
}

TEST(RunScriptReportsASyntaxError) {
	FakeDocuments docs = sample();
	FakeEngine engine(docs);
	engine.output.out = resultOut(
	    R"({"kind":"syntax","type":"SyntaxError","message":"expected ':'","line":2,"offset":5,)"
	    R"("stdout":"","stderr":""})");
	ToolStatus status;
	VwCli::core::runScript(args("/Users/me/plan.vwx", "if x\n  pass"), docs, engine, status);
	CHECK(status.code == ErrorCode::Internal);
	CHECK_EQ(
	    status.message,
	    std::string("スクリプトに構文エラーがあります（2 行目 5 桁: SyntaxError: expected ':'）"));
	CHECK_EQ(status.detail,
	         must(R"({"reason":"script_error","kind":"syntax","type":"SyntaxError",)"
	              R"("message":"expected ':'","line":2,"offset":5,"stdout":"","stderr":""})"));
	// 失敗しても undo の記録を閉じる。
	CHECK_EQ(docs.count("end undo"), 1);
}

TEST(RunScriptReportsAnExceptionWithTheTraceback) {
	FakeDocuments docs = sample();
	FakeEngine engine(docs);
	engine.output.out = resultOut(
	    R"({"kind":"error","type":"RuntimeError","message":"だめ","line":2,)"
	    R"("traceback":"Traceback ...\nRuntimeError: だめ\n","stdout":"1\n","stderr":""})");
	ToolStatus status;
	VwCli::core::runScript(args("/Users/me/other.vwx", "f()"), docs, engine, status);
	CHECK(status.code == ErrorCode::Internal);
	CHECK_EQ(status.message,
	         std::string("スクリプトが例外で停止しました（2 行目: RuntimeError: だめ）"));
	CHECK_EQ(status.detail,
	         must(R"({"reason":"script_error","kind":"error","type":"RuntimeError",)"
	              R"("message":"だめ","line":2,"traceback":"Traceback ...\nRuntimeError: だめ\n",)"
	              R"("stdout":"1\n","stderr":""})"));
	CHECK_EQ(docs.actions(),
	         (std::vector<std::string>{"switch 22", undoAction(), "run", "end undo", "switch 11"}));
}

TEST(RunScriptReportsAnExceptionWithoutALine) {
	FakeDocuments docs = sample();
	FakeEngine engine(docs);
	engine.output.out =
	    resultOut(R"({"kind":"error","type":"KeyboardInterrupt","message":"","line":null,)"
		          R"("traceback":"KeyboardInterrupt\n","stdout":"","stderr":""})");
	ToolStatus status;
	VwCli::core::runScript(args("/Users/me/plan.vwx", "x"), docs, engine, status);
	CHECK_EQ(status.message, std::string("スクリプトが例外で停止しました（KeyboardInterrupt: ）"));
	CHECK_EQ(*status.detail.find("line"), Json());
}

TEST(RunScriptTreatsExitZeroAsSuccess) {
	FakeDocuments docs = sample();
	FakeEngine engine(docs);
	engine.output.out =
	    resultOut(R"({"kind":"exit","exit_code":0,"message":"","stdout":"done\n","stderr":""})");
	ToolStatus status;
	Json result =
	    VwCli::core::runScript(args("/Users/me/plan.vwx", "sys.exit()"), docs, engine, status);
	CHECK(status.code == ErrorCode::None);
	CHECK_EQ(result, must(R"({"document":"/Users/me/plan.vwx","stdout":"done\n","stderr":""})"));
}

TEST(RunScriptReportsANonZeroExit) {
	FakeDocuments docs = sample();
	FakeEngine engine(docs);
	engine.output.out =
	    resultOut(R"({"kind":"exit","exit_code":1,"message":"bye","stdout":"","stderr":""})");
	ToolStatus status;
	VwCli::core::runScript(args("/Users/me/plan.vwx", "sys.exit('bye')"), docs, engine, status);
	CHECK(status.code == ErrorCode::Internal);
	CHECK_EQ(status.message,
	         std::string("スクリプトが sys.exit で終了コード 1 を返しました（bye）"));
	CHECK_EQ(status.detail, must(R"({"reason":"script_error","kind":"exit","message":"bye",)"
	                             R"("exit_code":1,"stdout":"","stderr":""})"));
}

TEST(RunScriptReportsAnEngineThatProducedNoResult) {
	FakeDocuments docs = sample();
	FakeEngine engine(docs);
	engine.output.begin = 3;
	engine.output.err = "boom";
	ToolStatus status;
	VwCli::core::runScript(args("/Users/me/plan.vwx", "print(1)"), docs, engine, status);
	CHECK(status.code == ErrorCode::Internal);
	CHECK_EQ(status.detail, must(R"({"reason":"script_not_run","begin":3,"run":0,"stdout":"",)"
	                             R"("stderr":"boom"})"));
	CHECK_EQ(docs.count("end undo"), 1);
}

TEST(RunScriptUsesTheLastResultLine) {
	FakeDocuments docs = sample();
	FakeEngine engine(docs);
	// 利用者が sys.__stdout__ に印を書き込んでも、包みが最後に書き出した行を使用する。行の途中の
	// 印は使用しない。
	engine.output.out =
	    std::string(VwCli::core::kResultMarker) +
	    R"({"kind":"error","type":"X","message":"","line":1,"stdout":"","stderr":""})" +
	    resultOut(R"({"kind":"ok","stdout":"real","stderr":""})") + "x " +
	    std::string(VwCli::core::kResultMarker) + R"({"kind":"error"})" + "\n";
	ToolStatus status;
	Json result =
	    VwCli::core::runScript(args("/Users/me/plan.vwx", "print(1)"), docs, engine, status);
	CHECK(status.code == ErrorCode::None);
	CHECK_EQ(*result.find("stdout"), Json::string("real"));
}

TEST(RunScriptRejectsAResultItCannotRead) {
	for (const char *line : {R"({"kind":"ok")", R"({"kind":"done","stdout":""})", R"([1])"}) {
		FakeDocuments docs = sample();
		FakeEngine engine(docs);
		engine.output.out = resultOut(line);
		ToolStatus status;
		VwCli::core::runScript(args("/Users/me/plan.vwx", "print(1)"), docs, engine, status);
		CHECK(status.code == ErrorCode::Internal);
		CHECK_EQ(reasonOf(status), std::string("script_not_run"));
	}
}

TEST(RunScriptTruncatesLongOutput) {
	FakeDocuments docs = sample();
	FakeEngine engine(docs);
	std::string longText(VwCli::core::kMaxOutputBytes + 10, 'a');
	engine.output.out = resultOut(R"({"kind":"ok","stdout":")" + longText + R"(","stderr":"b"})");
	ToolStatus status;
	Json result =
	    VwCli::core::runScript(args("/Users/me/plan.vwx", "print(1)"), docs, engine, status);
	CHECK(status.code == ErrorCode::None);
	CHECK_EQ(result.find("stdout")->asString().size(), VwCli::core::kMaxOutputBytes);
	CHECK_EQ(*result.find("stdout_truncated"), Json::boolean(true));
	CHECK(result.find("stderr_truncated") == nullptr);
}

TEST(RunScriptClosesTheUndoAndRestoresTheFrontWhenRunningThrows) {
	FakeDocuments docs = sample();
	FakeEngine engine(docs);
	engine.runThrows = true;
	ToolStatus status;
	bool threw = false;
	try {
		VwCli::core::runScript(args("/Users/me/other.vwx", "print(1)"), docs, engine, status);
	} catch (const std::runtime_error &) {
		threw = true;
	}
	CHECK(threw);
	CHECK_EQ(docs.actions(),
	         (std::vector<std::string>{"switch 22", undoAction(), "run", "end undo", "switch 11"}));
}

TEST(RunScriptReturnsTheErrorOutputOnlyWhenItChanged) {
	TempDir dir;
	std::string path = dir.sub("Error Output");
	const std::string ok = resultOut(R"({"kind":"ok","stdout":"","stderr":""})");

	// 存在しないまま: 含めない。
	{
		FakeDocuments docs = sample();
		FakeEngine engine(docs);
		engine.errorPath = path;
		engine.output.out = ok;
		ToolStatus status;
		Json result = VwCli::core::runScript(args("/Users/me/plan.vwx", ""), docs, engine, status);
		CHECK(result.find("error_output") == nullptr);
	}
	// 実行の間に作成された: 含める（CRLF は LF にする）。
	{
		FakeDocuments docs = sample();
		FakeEngine engine(docs);
		engine.errorPath = path;
		engine.output.out = ok;
		engine.duringRun = [&] { writeText(path, "Handle variable is NIL.\r\nline 2\r\n"); };
		ToolStatus status;
		Json result = VwCli::core::runScript(args("/Users/me/plan.vwx", ""), docs, engine, status);
		CHECK(status.code == ErrorCode::None);
		CHECK_EQ(*result.find("error_output"), Json::string("Handle variable is NIL.\nline 2\n"));
	}
	// 変わらない（以前の失敗の内容が残っている）: 含めない。
	{
		FakeDocuments docs = sample();
		FakeEngine engine(docs);
		engine.errorPath = path;
		engine.output.out = ok;
		ToolStatus status;
		Json result = VwCli::core::runScript(args("/Users/me/plan.vwx", ""), docs, engine, status);
		CHECK(result.find("error_output") == nullptr);
	}
	// 同じ内容のまま書き直された: 含める。失敗の detail にも含める。
	{
		FakeDocuments docs = sample();
		FakeEngine engine(docs);
		engine.errorPath = path;
		engine.output.out = resultOut(
		    R"({"kind":"error","type":"E","message":"m","line":1,"traceback":"t","stdout":"","stderr":""})");
		engine.duringRun = [&] {
			writeText(path, "Handle variable is NIL.\r\nline 2\r\n");
			touch(path);
		};
		ToolStatus status;
		VwCli::core::runScript(args("/Users/me/plan.vwx", ""), docs, engine, status);
		CHECK(status.code == ErrorCode::Internal);
		CHECK_EQ(*status.detail.find("error_output"),
		         Json::string("Handle variable is NIL.\nline 2\n"));
	}
}

TEST(RunScriptMarksTheErrorOutputTruncatedEvenWhenCrlfShortensIt) {
	// CRLF を LF にした後の長さで判定するため、読み取りが上限の 1 バイト先で止まると、
	// 正規化した後に上限を下回り、切り詰めたことを示さない。
	TempDir dir;
	std::string path = dir.sub("Error Output");
	std::string text;
	for (std::size_t i = 0; i < VwCli::core::kMaxOutputBytes / 2 + 10; ++i) {
		text += "a\r\n";
	}
	FakeDocuments docs = sample();
	FakeEngine engine(docs);
	engine.errorPath = path;
	engine.output.out = resultOut(R"({"kind":"ok","stdout":"","stderr":""})");
	engine.duringRun = [&] { writeText(path, text); };
	ToolStatus status;
	Json result = VwCli::core::runScript(args("/Users/me/plan.vwx", ""), docs, engine, status);
	CHECK(status.code == ErrorCode::None);
	CHECK_EQ(result.find("error_output")->asString().size(), VwCli::core::kMaxOutputBytes);
	CHECK_EQ(*result.find("error_output_truncated"), Json::boolean(true));
}

TEST(ReadStampedReturnsTheDataAndTheModifiedTime) {
	TempDir dir;
	std::string path = dir.sub("stamped.txt");
	CHECK(!files::readStamped(path, 16));
	writeText(path, "hello");
	std::optional<files::Stamped> first = files::readStamped(path, 16);
	REQUIRE(first);
	CHECK_EQ(first->data, std::string("hello"));
	std::optional<files::Stamped> limited = files::readStamped(path, 2);
	REQUIRE(limited);
	CHECK_EQ(limited->data, std::string("he"));
	touch(path);
	std::optional<files::Stamped> second = files::readStamped(path, 16);
	REQUIRE(second);
	CHECK_EQ(second->data, std::string("hello"));
	CHECK(second->modified != first->modified);
	CHECK(!files::readStamped(dir.utf8Path(), 16));
}

TEST(RunScriptReportsASyntaxErrorWithoutAPosition) {
	struct Case {
		std::string line;
		std::string message;
	};
	const std::string rest = R"("stdout":"","stderr":""})";
	const Case cases[] = {
	    {R"({"kind":"syntax","type":"ValueError","message":"null bytes","line":null,)"
		 R"("offset":null,)" +
		     rest,
		 "スクリプトに構文エラーがあります（ValueError: null bytes）"},
	    // 複雑すぎて解析できないソース（compile の MemoryError）。
	    {R"({"kind":"syntax","type":"MemoryError","message":"too complex","line":null,)"
		 R"("offset":null,)" +
		     rest,
		 "スクリプトに構文エラーがあります（MemoryError: too complex）"},
	    {R"({"kind":"syntax","type":"SyntaxError","message":"m","line":4,"offset":null,)" + rest,
		 "スクリプトに構文エラーがあります（4 行目: SyntaxError: m）"}};
	for (const Case &c : cases) {
		FakeDocuments docs = sample();
		FakeEngine engine(docs);
		engine.output.out = resultOut(c.line);
		ToolStatus status;
		VwCli::core::runScript(args("/Users/me/plan.vwx", "x"), docs, engine, status);
		CHECK(status.code == ErrorCode::Internal);
		CHECK_EQ(status.message, c.message);
		CHECK_EQ(*status.detail.find("offset"), Json());
	}
}

TEST(RunScriptReportsAnExitWithoutACode) {
	FakeDocuments docs = sample();
	FakeEngine engine(docs);
	// 結果の行の末尾に改行が無くても読み取る。
	engine.output.out = "\n" + std::string(VwCli::core::kResultMarker) +
	                    R"({"kind":"exit","message":"","stdout":"","stderr":""})";
	ToolStatus status;
	VwCli::core::runScript(args("/Users/me/plan.vwx", "x"), docs, engine, status);
	CHECK(status.code == ErrorCode::Internal);
	CHECK_EQ(status.message,
	         std::string("スクリプトが sys.exit で終了コード （不明） を返しました"));
	CHECK_EQ(*status.detail.find("exit_code"), Json());
}

TEST(RunScriptReportsTheErrorOutputWhenTheEngineProducedNoResult) {
	TempDir dir;
	std::string path = dir.sub("ErrorOut.txt");
	FakeDocuments docs = sample();
	FakeEngine engine(docs);
	engine.errorPath = path;
	engine.duringRun = [&] { writeText(path, "a\rb\r\nc\r"); };
	ToolStatus status;
	VwCli::core::runScript(args("/Users/me/plan.vwx", "x"), docs, engine, status);
	CHECK_EQ(reasonOf(status), std::string("script_not_run"));
	// CRLF のみを LF にし、単独の CR は残す。
	CHECK_EQ(*status.detail.find("error_output"), Json::string("a\rb\nc\r"));
}

TEST(RunScriptKeepsTheOriginalExceptionWhenTheUndoCannotBeClosed) {
	FakeDocuments docs = sample();
	FakeEngine engine(docs);
	engine.runThrows = true;
	engine.endUndoThrows = true;
	ToolStatus status;
	bool original = false;
	try {
		VwCli::core::runScript(args("/Users/me/other.vwx", "x"), docs, engine, status);
	} catch (const std::runtime_error &) {
		original = true;
	} catch (const std::logic_error &) {
		original = false;
	}
	CHECK(original);
	CHECK_EQ(docs.actions(),
	         (std::vector<std::string>{"switch 22", undoAction(), "run", "end undo", "switch 11"}));
}
