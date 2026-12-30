#include "FakeDocuments.h"
#include "FakeEngine.h"
#include "TestSupport.h"

#include "core/GeneralNotes.h"
#include "core/Serve.h"

#include <string>
#include <string_view>
#include <vector>

// 一般注記のツール（general_notes・set_general_notes）の内 SDK に依存しない部分。引数の検査・
// 内蔵の Python へ渡す要求・実行の順・結果の形式を検証する。内蔵の Python そのものは CI で
// 実行しない（実機の確認で検証する。docs/plugin/verification.md）。

using VwCli::core::ErrorCode;
using VwCli::core::Json;
using VwCli::core::ToolKind;
using VwCli::core::ToolStatus;
using VwCli::test::FakeDocuments;
using VwCli::test::FakeEngine;
using VwCli::test::must;
using VwCli::test::reasonOf;

namespace {

FakeDocuments sample() {
	FakeDocuments docs;
	docs.open = {{"/Users/me/plan.vwx", false, true, 11},
	             {"/Users/me/other.vwx", false, false, 22}};
	return docs;
}

VwCli::core::EngineRun answer(std::string_view json) {
	VwCli::core::EngineRun run;
	run.out = "\n" + std::string(VwCli::core::kNotesMarker) + std::string(json) + "\n";
	return run;
}

// carries は source が request を渡す Python か。
bool carries(const std::string &source, std::string_view request) {
	return source.find("b64decode('" + VwCli::core::base64(request) + "')") != std::string::npos;
}

Json set(FakeDocuments &docs, FakeEngine &engine, std::string_view args, ToolStatus &status,
         const std::vector<std::string> &referenced = {}) {
	return VwCli::core::setGeneralNotes(
	    must(args), docs, engine, [&referenced] { return referenced; }, status);
}

}

static_assert(VwCli::core::kGeneralNotesSpec.kind == ToolKind::Read);
static_assert(VwCli::core::kSetGeneralNotesSpec.kind == ToolKind::Write);

TEST(GeneralNotesSchemasAreJson) {
	CHECK(must(VwCli::core::kGeneralNotesSpec.inputSchema).isObject());
	const Json schema = must(VwCli::core::kSetGeneralNotesSpec.inputSchema);
	const Json &display = *schema.find("properties")->find("display")->find("enum");
	CHECK_EQ(display.items().size(), VwCli::core::kNoteDisplays.size());
	for (std::size_t i = 0; i < display.items().size(); ++i) {
		CHECK_EQ(display.items()[i].asString(), std::string(VwCli::core::kNoteDisplays[i]));
	}
}

TEST(GeneralNotesReadsTheFrontDocumentWithoutUndo) {
	FakeDocuments docs = sample();
	FakeEngine engine(docs);
	engine.output = answer(R"({"ok":{"general_notes":[{"uuid":"A"},{"uuid":"B"}]}})");
	ToolStatus status;
	Json result = VwCli::core::generalNotes(must("{}"), docs, engine, status);
	CHECK(status.code == ErrorCode::None);
	CHECK_EQ(result.dump(),
	         std::string(R"({"general_notes":[{"uuid":"A"},{"uuid":"B"}],"count":2})"));
	CHECK(docs.actions() == std::vector<std::string>{"run"});
	CHECK(carries(engine.wrapped, R"({"op":"read"})"));
}

TEST(GeneralNotesAcceptsTheMarkerInsideANote) {
	FakeDocuments docs = sample();
	FakeEngine engine(docs);
	const std::string text = "x " + std::string(VwCli::core::kNotesMarker) + "{}";
	engine.output = answer(R"({"ok":{"general_notes":[{"title":")" + text + R"("}]}})");
	ToolStatus status;
	Json result = VwCli::core::generalNotes(must("{}"), docs, engine, status);
	CHECK(status.code == ErrorCode::None);
	CHECK_EQ(result.find("general_notes")->items().at(0).find("title")->asString(), text);
}

TEST(GeneralNotesFailsWithoutADocument) {
	FakeDocuments docs;
	FakeEngine engine(docs);
	ToolStatus status;
	(void)VwCli::core::generalNotes(must("{}"), docs, engine, status);
	CHECK(status.code == ErrorCode::Internal);
	CHECK_EQ(reasonOf(status), std::string("no_document"));
	CHECK(docs.actions().empty());
}

TEST(SetGeneralNotesCreatesInOneUndoEvent) {
	FakeDocuments docs = sample();
	FakeEngine engine(docs);
	engine.outputs = {answer(R"({"ok":{"uuid":"A"}})"), answer(R"({"ok":{}})"),
	                  answer(R"({"ok":{"uuid":"A","title":"T"}})")};
	ToolStatus status;
	Json result = set(docs, engine,
	                  R"({"document":"/Users/me/other.vwx","layer":"S1","x":0,"y":-2.5,)"
	                  R"("title":"T","notes":["a","b\nc"],"width":9e3,"columns":2.0})",
	                  status);
	CHECK(status.code == ErrorCode::None);
	CHECK_EQ(result.dump(),
	         std::string(R"({"document":"/Users/me/other.vwx","uuid":"A","title":"T"})"));
	CHECK(docs.actions() ==
	      (std::vector<std::string>{"switch 22",
	                                "undo " + std::string(VwCli::core::kSetGeneralNotesUndoName),
	                                "run", "run", "run", "end undo", "switch 11"}));
	CHECK_EQ(engine.sources.size(), std::size_t{3});
	CHECK(carries(engine.sources[0],
	              R"({"op":"write","set":{"title":"T","columns":2,"notes":["a","b\nc"]},)"
	              R"("layer":"S1","x":0,"y":-2.5})"));
	// 幅は、本文を書き込んだ実行が終わった後に別の実行で書き込む。
	CHECK(carries(engine.sources[1], R"({"op":"geometry","uuid":"A","set":{"width":9000}})"));
	CHECK(carries(engine.sources[2], R"({"op":"read","uuid":"A","expect":{"title":"T","columns":2,)"
	                                 R"("notes":["a","b\nc"],"width":9000}})"));
}

TEST(SetGeneralNotesChangesOnlyTheGivenItems) {
	FakeDocuments docs = sample();
	FakeEngine engine(docs);
	engine.outputs = {answer(R"({"ok":{"uuid":"A"}})"),
	                  answer(R"({"ok":{"uuid":"A","not_applied":["notes"]}})")};
	ToolStatus status;
	Json result =
	    set(docs, engine, R"({"document":"/Users/me/plan.vwx","uuid":"A","notes":[]})", status);
	CHECK(status.code == ErrorCode::None);
	CHECK(carries(engine.sources.at(0), R"({"op":"write","set":{"notes":[]},"uuid":"A"})"));
	CHECK_EQ(engine.sources.size(), std::size_t{2});
	CHECK_EQ(result.find("not_applied")->dump(), std::string(R"(["notes"])"));
}

TEST(SetGeneralNotesPassesTheReferencedLayers) {
	FakeDocuments docs = sample();
	FakeEngine engine(docs);
	engine.output = answer(R"({"code":"layer_referenced","message":"NNA#1_1F"})");
	ToolStatus status;
	(void)set(docs, engine, R"({"document":"/Users/me/plan.vwx","uuid":"A","title":"T"})", status,
	          {"NNA#1_1F", "2F"});
	CHECK(
	    carries(engine.sources.at(0),
		        R"({"op":"write","set":{"title":"T"},"uuid":"A","referenced":["NNA#1_1F","2F"]})"));
	CHECK_EQ(engine.sources.size(), std::size_t{1});
	CHECK_EQ(reasonOf(status), std::string("layer_referenced"));
}

TEST(SetGeneralNotesRejectsBadArguments) {
	const std::vector<std::string> bad = {
	    R"("notes":["a"])",
	    R"("uuid":"A","layer":"S1","notes":["a"])",
	    R"("uuid":"A")",
	    R"("uuid":"A","x":1,"title":"T")",
	    R"("layer":"S1","x":0,"y":0,"notes":["a"])",
	    R"("layer":"S1","x":0,"y":0,"width":100)",
	    R"("uuid":"A","notes":["a",""])",
	    R"("uuid":"A","notes":"a")",
	    R"("uuid":"A","notes":[1])",
	    R"("uuid":"A","display":"numbers")",
	    R"("uuid":"A","alignment":"Auto")",
	    R"("uuid":"A","columns":5)",
	    R"("uuid":"A","width":0)",
	    R"("uuid":"A","width":1e999)",
	    R"("uuid":"A","text_size":"3")",
	    R"("uuid":"A","title":null)",
	    R"("uuid":"A","title":"T","size":1)",
	};
	for (const std::string &item : bad) {
		FakeDocuments docs = sample();
		FakeEngine engine(docs);
		ToolStatus status;
		(void)set(docs, engine, R"({"document":"/Users/me/plan.vwx",)" + item + "}", status);
		CHECK(status.code == ErrorCode::InvalidArgs);
		CHECK(docs.actions().empty());
	}
}

TEST(SetGeneralNotesStopsAtTheFirstFailure) {
	const std::string change = R"({"document":"/Users/me/plan.vwx","uuid":"A","width":10})";
	FakeDocuments docs = sample();
	FakeEngine engine(docs);
	engine.output = answer(R"({"code":"invalid_args","message":"no such uuid"})");
	ToolStatus status;
	(void)set(docs, engine, change, status);
	CHECK(status.code == ErrorCode::InvalidArgs);
	CHECK(status.message.find("no such uuid") != std::string::npos);
	CHECK_EQ(engine.sources.size(), std::size_t{1});
	CHECK_EQ(docs.count("end undo"), 1);

	engine.output = answer(R"({"code":"script_error","message":"KeyError: 'x'"})");
	ToolStatus error;
	(void)set(docs, engine, change, error);
	CHECK(error.code == ErrorCode::Internal);
	CHECK_EQ(reasonOf(error), std::string("script_error"));

	engine.output = VwCli::core::EngineRun{0, 1, "", "boom"};
	ToolStatus notRun;
	(void)set(docs, engine, change, notRun);
	CHECK(notRun.code == ErrorCode::Internal);
	CHECK_EQ(reasonOf(notRun), std::string("script_not_run"));

	engine.runThrows = true;
	ToolStatus thrown;
	bool caught = false;
	try {
		(void)set(docs, engine, change, thrown);
	} catch (const std::runtime_error &) {
		caught = true;
	}
	CHECK(caught);
	CHECK_EQ(docs.count("end undo"), 4);
}

TEST(GeneralNotesRejectsUnknownArguments) {
	FakeDocuments docs = sample();
	FakeEngine engine(docs);
	ToolStatus status;
	(void)VwCli::core::generalNotes(must(R"({"layer":"S1"})"), docs, engine, status);
	CHECK(status.code == ErrorCode::InvalidArgs);
	CHECK(docs.actions().empty());
}

TEST(SetGeneralNotesReportsAGeometryFailure) {
	FakeDocuments docs = sample();
	FakeEngine engine(docs);
	engine.outputs = {answer(R"({"ok":{"uuid":"A"}})"),
	                  answer(R"({"code":"script_error","message":"boom"})")};
	ToolStatus status;
	(void)set(docs, engine, R"({"document":"/Users/me/plan.vwx","uuid":"A","width":10})", status);
	CHECK_EQ(reasonOf(status), std::string("script_error"));
	// 幅の書き込みに失敗したら、読み戻さずに undo の記録を閉じる。
	CHECK_EQ(engine.sources.size(), std::size_t{2});
	CHECK_EQ(docs.count("end undo"), 1);
}
