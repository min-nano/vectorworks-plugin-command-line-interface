#include "TestSupport.h"

#include "core/Files.h"
#include "core/Interop.h"
#include "core/Protocol.h"
#include "core/Serve.h"

#include <filesystem>
#include <fstream>
#include <map>
#include <optional>
#include <stdexcept>
#include <string>
#include <string_view>
#include <utility>
#include <vector>

// 他のプラグイン（提供者）のツール（docs/plugin/interop.md）。提供者の記述は擬似の
// ProviderCatalog、ルーチンの呼び出しは擬似の ProviderLink で模倣する。

using VwCli::core::ArgShape;
using VwCli::core::ArgValue;
using VwCli::core::CallOutcome;
using VwCli::core::callProviderTool;
using VwCli::core::DirectoryCatalog;
using VwCli::core::ErrorCode;
using VwCli::core::findArgType;
using VwCli::core::findProviderTool;
using VwCli::core::Json;
using VwCli::core::listProviders;
using VwCli::core::pluginsDirOf;
using VwCli::core::ProviderCatalog;
using VwCli::core::ProviderLink;
using VwCli::core::ProviderListing;
using VwCli::core::Providers;
using VwCli::core::ProviderSource;
using VwCli::core::ProviderState;
using VwCli::core::ProviderTool;
using VwCli::core::RegisteredRoutine;
using VwCli::core::sameRoutineName;
using VwCli::core::Server;
using VwCli::core::Tool;
using VwCli::core::ToolContext;
using VwCli::core::ToolKind;
using VwCli::core::ToolStatus;
using VwCli::core::validProviderName;
using VwCli::core::validRoutineName;
using VwCli::core::validToolName;
using VwCli::test::Caller;
using VwCli::test::kNow;
using VwCli::test::must;
using VwCli::test::reasonOf;
using VwCli::test::TempDir;

namespace {

class FakeCatalog : public ProviderCatalog {
public:
	std::vector<ProviderSource> sources;
	int loads = 0;
	std::vector<ProviderSource> load() override {
		++loads;
		return sources;
	}
};

// FakeLink はルーチンを模倣する。registrations は Vectorworks に登録されたシグネチャ（登録の順）、
// routines は呼び出せるルーチンで、関数が引数と戻り値を書き換える。
class FakeLink : public ProviderLink {
public:
	using Routine = CallOutcome (*)(std::vector<ArgValue> &, std::optional<ArgValue> &);
	std::vector<std::pair<std::string, RegisteredRoutine>> registrations;
	std::map<std::string, Routine> routines;
	std::vector<std::string> calls;
	// 最後の呼び出しの引数と種類。
	std::vector<ArgValue> lastArgs;
	std::optional<ToolKind> lastKind;
	bool throws = false;

	// add はルーチンを登録し、呼び出せるようにする。
	void add(const std::string &name, Routine routine, bool hasReturn, std::vector<int> types) {
		registrations.emplace_back(name, RegisteredRoutine{hasReturn, std::move(types)});
		routines[name] = routine;
	}

	std::vector<RegisteredRoutine> registered(const std::string &routine) override {
		std::vector<RegisteredRoutine> found;
		for (const auto &[name, registration] : registrations) {
			if (sameRoutineName(name, routine)) {
				found.push_back(registration);
			}
		}
		return found;
	}

	CallOutcome call(const std::string &routine, ToolKind kind, std::vector<ArgValue> &args,
	                 std::optional<ArgValue> &result) override {
		calls.push_back(routine);
		lastKind = kind;
		if (throws) {
			throw std::runtime_error("壊れた");
		}
		auto found = routines.find(routine);
		if (found == routines.end()) {
			return CallOutcome::Absent;
		}
		// 出力の欄は 0 で受け取る（ProviderLink::call の規約）。
		for (const ArgValue &arg : args) {
			if (arg.type->direction == VwCli::core::ArgDirection::Out) {
				CHECK(arg.integer == 0 && arg.real == 0 && !arg.boolean && arg.text.empty() &&
				      arg.x == 0 && arg.y == 0 && arg.z == 0 && arg.red == 0 && arg.green == 0 &&
				      arg.blue == 0);
			}
		}
		CallOutcome outcome = found->second(args, result);
		lastArgs = args;
		return outcome;
	}
};

// Demo_Import(ifc: STRING; scale: LONGINT; VAR count: LONGINT; VAR status: STRING): BOOLEAN
CallOutcome demoImport(std::vector<ArgValue> &args, std::optional<ArgValue> &result) {
	if (args.at(0).text == "missing.ifc") {
		args.at(3).text =
		    R"({"ok":false,"code":"invalid_args","error":"IFC が見つかりません","detail":{"reason":"ifc_missing"}})";
		if (result) {
			result->boolean = false;
		}
		return CallOutcome::Called;
	}
	args.at(2).integer = args.at(1).integer * 2;
	args.at(3).text = R"({"ok":true})";
	if (result) {
		result->boolean = true;
	}
	return CallOutcome::Called;
}

// Demo_Look(at: point; turn: REAL): point の 3D（入出力と実数・点）。
CallOutcome demoLook(std::vector<ArgValue> &args, std::optional<ArgValue> &result) {
	if (result) {
		result->x = args.at(0).x + 1;
		result->y = args.at(0).y + 2;
	}
	args.at(1).real = args.at(1).real * 2;
	return CallOutcome::Called;
}

// Demo_Shapes: 16 ビットの整数・真偽の入出力・3 次元の点とベクトル・文字列の出力・実数の戻り値。
CallOutcome demoShapes(std::vector<ArgValue> &args, std::optional<ArgValue> &result) {
	args.at(1).boolean = !args.at(1).boolean;
	args.at(3).x = args.at(2).x;
	args.at(3).y = args.at(2).y;
	args.at(3).z = args.at(2).z * 2;
	args.at(4).text = "n" + std::to_string(args.at(0).integer);
	if (result) {
		result->real = 0.5;
	}
	return CallOutcome::Called;
}

CallOutcome wrongType(std::vector<ArgValue> &, std::optional<ArgValue> &) {
	return CallOutcome::WrongType;
}

const char *const kDemoTools = R"({"format":1,"tools":[
  {"name":"import_ifc","description":"取り込む","kind":"write","routine":"Demo_Import",
   "params":[{"name":"ifc","type":"kStringArgType","description":"IFC のパス"},
             {"name":"scale","type":"kLongArgType","default":100},
             {"name":"count","type":"kLongVarArgType"},
             {"name":"status","type":"kStringVarArgType","role":"status"}],
   "return":{"type":"kBooleanArgType"}},
  {"name":"look.at","description":"見る","kind":"read","routine":"Demo_Look",
   "params":[{"name":"at","type":"kPointArgType"},{"name":"turn","type":"kRealInOutArgType"}],
   "return":{"type":"kPointArgType"}},
  {"name":"plain","description":"既定の種類","routine":"Demo_Plain"},
  {"name":"later","description":"未知の種類","kind":"later","routine":"Demo_Later"},
  {"name":"tint","description":"色の出力（記述できない）","routine":"Demo_Tint",
   "params":[{"name":"c","type":"kColorVarArgType"}]},
  {"name":"shapes","description":"型","kind":"app","routine":"Demo_Shapes",
   "params":[{"name":"small","type":"kIntegerArgType"},{"name":"flag","type":"kBooleanInOutArgType"},
             {"name":"where","type":"k3DPointArgType"},{"name":"dir","type":"kVectorVarArgType"},
             {"name":"note","type":"kStringVarArgType"}],
   "return":{"type":"kRealArgType"}}
]})";

ProviderSource demoSource() { return ProviderSource{"my-demo", kDemoTools, ""}; }

FakeLink demoLink() {
	FakeLink link;
	// 型の値は SDK の EPluginLibraryArgType（戻り値は最後の欄）。
	link.add("Demo_Import", demoImport, true, {18, 3, 4, 19, 16});
	link.add("Demo_Look", demoLook, true, {9, 43, 9});
	link.add("Demo_Shapes", demoShapes, true, {1, 42, 12, 15, 19, 5});
	link.add("Demo_Plain",
	         [](std::vector<ArgValue> &, std::optional<ArgValue> &) { return CallOutcome::Called; },
	         false, {});
	return link;
}

const ProviderTool &mustFind(const std::vector<ProviderListing> &listings, std::string_view name) {
	const ProviderTool *tool = findProviderTool(listings, name);
	if (!tool) {
		VwCli::test::fail(__FILE__, __LINE__, "ツールが掲載されていません: " + std::string(name));
		static const ProviderTool none;
		return none;
	}
	return *tool;
}

Json own(const Json &, const ToolContext &, ToolStatus &) { return Json::object(); }

const Tool kTools[] = {{{"own", "自身", "{}", ToolKind::Read}, own}};

}

TEST(InteropNames) {
	CHECK(validToolName("my-demo.import_ifc"));
	CHECK(validToolName("a.b-c.d"));
	CHECK(!validToolName("a..b"));
	CHECK(!validToolName(".a"));
	CHECK(!validToolName("a."));
	CHECK(!validToolName("A"));
	CHECK(!validToolName("@tools"));
	CHECK(validProviderName("my-plugin"));
	CHECK(!validProviderName(""));
	CHECK(!validProviderName("a.b"));
	CHECK(!validProviderName("My"));
	CHECK(findArgType("kStringVarArgType") != nullptr);
	CHECK(findArgType("kHandleArgType") == nullptr);
	CHECK(findArgType("kColorVarArgType") == nullptr);
	CHECK(findArgType("string") == nullptr);
	CHECK_EQ(findArgType("kRGBColorRecVarArgType")->code, 35);
	// ルーチンの名前は <接頭辞>_<名前>（ASCII の英数字と _。Python の識別子になる）。
	for (const char *name : {"MinNanoStructure_ImportIfc", "a_b", "P1_x_2", "P__"}) {
		CHECK(validRoutineName(name));
	}
	for (const char *name :
	     {"", "Plain", "_P", "P_", "1P_x", "P-x_y", "P_x.y", "P_x y", "P_日本"}) {
		CHECK(!validRoutineName(name));
	}
	CHECK(sameRoutineName("Demo_Import", "demo_IMPORT"));
	CHECK(!sameRoutineName("Demo_Import", "Demo_Import2"));
}

TEST(InteropPluginsDir) {
	CHECK_EQ(pluginsDirOf("/u/Plug-Ins/cli/spool").value_or(""), std::string("/u/Plug-Ins"));
	CHECK(!pluginsDirOf("spool"));
	CHECK(!pluginsDirOf("/cli/spool"));
}

TEST(InteropListsTools) {
	FakeCatalog catalog;
	catalog.sources = {demoSource()};
	std::vector<ProviderListing> listings = listProviders(catalog);
	REQUIRE(listings.size() == 1);
	const ProviderListing &listing = listings[0];
	CHECK(listing.state == ProviderState::Listed);
	REQUIRE(listing.tools.size() == 4);
	CHECK_EQ(listing.tools[0].name, std::string("my-demo.import_ifc"));
	CHECK(listing.tools[0].kind == ToolKind::Write);
	CHECK(listing.tools[1].kind == ToolKind::Read);
	// kind を示さないツールは write。
	CHECK(listing.tools[2].kind == ToolKind::Write);
	CHECK(listing.tools[3].kind == ToolKind::App);
	CHECK_EQ(
	    listing.tools[3].inputSchema,
	    must(
	        R"({"type":"object","properties":{)"
	        R"("small":{"type":"integer","minimum":-32768,"maximum":32767},)"
	        R"("flag":{"type":"boolean"},)"
	        R"("where":{"type":"object","properties":{"x":{"type":"number"},"y":{"type":"number"},)"
	        R"("z":{"type":"number"}},"required":["x","y","z"],"additionalProperties":false}},)"
	        R"("additionalProperties":false,"required":["small","flag","where"]})"));
	// 入力・入出力の引数から JSON Schema を作る（出力は含めない。default のあるものは必須でない）。
	CHECK_EQ(
	    listing.tools[0].inputSchema,
	    must(
	        R"({"type":"object","properties":{)"
	        R"("ifc":{"type":"string","description":"IFC のパス"},)"
	        R"("scale":{"type":"integer","minimum":-2147483648,"maximum":2147483647,"default":100}},)"
	        R"("additionalProperties":false,"required":["ifc"]})"));
	CHECK_EQ(
	    listing.tools[1].inputSchema,
	    must(
	        R"({"type":"object","properties":{)"
	        R"("at":{"type":"object","properties":{"x":{"type":"number"},"y":{"type":"number"}},)"
	        R"("required":["x","y"],"additionalProperties":false},)"
	        R"("turn":{"type":"number"}},"additionalProperties":false,"required":["at","turn"]})"));
	// 未知の種類と、記述できない型のツールは掲載せず、理由を示す。
	REQUIRE(listing.skipped.size() == 2);
	CHECK_EQ(listing.skipped[0].name, std::string("my-demo.later"));
	CHECK_EQ(listing.skipped[1].name, std::string("my-demo.tint"));
}

TEST(InteropRejectsInvalidFiles) {
	const char *const files[] = {"not json",        "[]",
	                             R"({"tools":[]})", R"({"format":2,"tools":[]})",
	                             R"({"format":1})", R"({"format":1,"tools":{}})"};
	for (const char *text : files) {
		FakeCatalog catalog;
		catalog.sources = {ProviderSource{"p", text, ""}};
		std::vector<ProviderListing> listings = listProviders(catalog);
		REQUIRE(listings.size() == 1);
		CHECK(listings[0].state == ProviderState::Invalid);
		CHECK(!listings[0].error.empty());
	}
	FakeCatalog unreadable;
	unreadable.sources = {ProviderSource{"p", std::nullopt, "大きすぎます"}};
	CHECK_EQ(listProviders(unreadable).at(0).error, std::string("大きすぎます"));
}

TEST(InteropSkipsInvalidTools) {
	const char *const tools[] = {
	    R"({"description":"","routine":"P_R"})",
	    R"({"name":"A","description":"","routine":"P_R"})",
	    R"({"name":"a","routine":"P_R"})",
	    R"({"name":"a","description":""})",
	    R"({"name":"a","description":"","routine":""})",
	    R"({"name":"a","description":"","routine":"P_R","kind":1})",
	    R"({"name":"a","description":"","routine":"P_R","params":{}})",
	    R"({"name":"a","description":"","routine":"P_R","params":[1]})",
	    R"({"name":"a","description":"","routine":"P_R","params":[{"name":"x","type":"kHandleArgType"}]})",
	    R"({"name":"a","description":"","routine":"P_R","params":[{"type":"kLongArgType"}]})",
	    R"({"name":"a","description":"","routine":"P_R","params":[{"name":"x","type":"kLongArgType"},{"name":"x","type":"kLongArgType"}]})",
	    R"({"name":"a","description":"","routine":"P_R","params":[{"name":"x","type":"kLongVarArgType","default":1}]})",
	    R"({"name":"a","description":"","routine":"P_R","params":[{"name":"x","type":"kLongArgType","default":"1"}]})",
	    R"({"name":"a","description":"","routine":"P_R","params":[{"name":"x","type":"kLongVarArgType","role":"status"}]})",
	    R"({"name":"a","description":"","routine":"P_R","params":[{"name":"x","type":"kStringArgType","role":"status"}]})",
	    R"({"name":"a","description":"","routine":"P_R","params":[{"name":"x","type":"kStringVarArgType","role":"other"}]})",
	    R"({"name":"a","description":"","routine":"P_R","return":{"type":"kLongVarArgType"}})",
	    R"({"name":"a","description":"","routine":"P_R","return":{"type":"kRGBColorRecVarArgType"}})",
	    R"({"name":"a","description":"","routine":"P_R","params":[{"name":"x","type":"kColorVarArgType"}]})",
	    R"({"name":"a","description":"","routine":"R"})",
	    R"({"name":"a","description":"","routine":"P.R"})",
	    R"({"name":"a","description":"","routine":"P-x_R"})",
	    R"({"name":"a","description":"","routine":1})",
	    R"({"name":"a","description":"","routine":"P_R","return":{"type":"kLongArgType","role":"status"}})",
	    (R"({"name":"a","description":"","routine":"P_R","return":{"type":"kStringArgType","role":"status"},)"
		 R"("params":[{"name":"x","type":"kStringVarArgType","role":"status"}]})"),
	    (R"({"name":"a","description":"","routine":"P_R","params":[)"
		 R"({"name":"a1","type":"kLongArgType"},{"name":"a2","type":"kLongArgType"},{"name":"a3","type":"kLongArgType"},)"
		 R"({"name":"a4","type":"kLongArgType"},{"name":"a5","type":"kLongArgType"},{"name":"a6","type":"kLongArgType"},)"
		 R"({"name":"a7","type":"kLongArgType"},{"name":"a8","type":"kLongArgType"},{"name":"a9","type":"kLongArgType"},)"
		 R"({"name":"a10","type":"kLongArgType"},{"name":"a11","type":"kLongArgType"},{"name":"a12","type":"kLongArgType"}]})"),
	};
	for (const char *tool : tools) {
		FakeCatalog catalog;
		catalog.sources = {
		    ProviderSource{"p", std::string(R"({"format":1,"tools":[)") + tool + "]}", ""}};
		std::vector<ProviderListing> listings = listProviders(catalog);
		REQUIRE(listings.size() == 1);
		CHECK(listings[0].state == ProviderState::Listed);
		CHECK(listings[0].tools.empty());
		CHECK_EQ(listings[0].skipped.size(), std::size_t{1});
	}
}

TEST(InteropSkipsDuplicates) {
	FakeCatalog catalog;
	// 同じ名前のツールは 2 つ目を掲載しない。同じルーチン（大文字と小文字を区別しない）を記述した
	// ツールは、提供者を跨いでも いずれも掲載しない。
	catalog.sources = {
	    ProviderSource{"a",
		               R"({"format":1,"tools":[{"name":"x","description":"","routine":"A_R1"},)"
		               R"({"name":"x","description":"","routine":"A_R2"},)"
		               R"({"name":"y","description":"","routine":"P_Shared"}]})",
		               ""},
	    ProviderSource{
	        "b", R"({"format":1,"tools":[{"name":"z","description":"","routine":"p_SHARED"}]})",
	        ""}};
	std::vector<ProviderListing> listings = listProviders(catalog);
	REQUIRE(listings.size() == 2);
	REQUIRE(listings[0].tools.size() == 1);
	CHECK_EQ(listings[0].tools[0].name, std::string("a.x"));
	CHECK_EQ(listings[0].skipped.size(), std::size_t{2});
	CHECK(listings[1].tools.empty());
	CHECK_EQ(listings[1].skipped.size(), std::size_t{1});
}

TEST(InteropCallsRoutines) {
	FakeCatalog catalog;
	catalog.sources = {demoSource()};
	std::vector<ProviderListing> listings = listProviders(catalog);
	FakeLink link = demoLink();

	// 成功: 戻り値は return、出力は out（成否の出力は含めない）。default で埋める。
	ToolStatus status;
	Json result = callProviderTool(link, mustFind(listings, "my-demo.import_ifc"),
	                               must(R"({"ifc":"a.ifc"})"), status);
	CHECK(status.code == ErrorCode::None);
	CHECK_EQ(result, must(R"({"return":true,"out":{"count":200}})"));
	CHECK_EQ(link.lastArgs.at(1).integer, std::int64_t{100});
	// ツールの種類を渡す（提供者が開いたままにした undo の記録の扱いを決める）。
	CHECK(link.lastKind == ToolKind::Write);

	// 提供者が成否の出力で返した失敗は、そのまま返す。
	status = {};
	callProviderTool(link, mustFind(listings, "my-demo.import_ifc"),
	                 must(R"({"ifc":"missing.ifc","scale":-3})"), status);
	CHECK(status.code == ErrorCode::InvalidArgs);
	CHECK_EQ(status.message, std::string("IFC が見つかりません"));
	CHECK_EQ(reasonOf(status), std::string("ifc_missing"));

	// 点・実数・入出力。
	status = {};
	result = callProviderTool(link, mustFind(listings, "my-demo.look.at"),
	                          must(R"({"at":{"x":1.5,"y":-2},"turn":0.25})"), status);
	CHECK(status.code == ErrorCode::None);
	CHECK_EQ(result, must(R"({"return":{"x":2.5,"y":0},"out":{"turn":0.5}})"));

	// 16 ビットの整数・真偽・3 次元の点とベクトル・文字列・実数。
	status = {};
	result =
	    callProviderTool(link, mustFind(listings, "my-demo.shapes"),
		                 must(R"({"small":-7,"flag":true,"where":{"x":1,"y":2,"z":3}})"), status);
	CHECK(status.code == ErrorCode::None);
	CHECK_EQ(result, must(R"({"return":0.5,"out":{"flag":false,"dir":{"x":1,"y":2,"z":6},)"
	                      R"("note":"n-7"}})"));

	// 0 に近すぎる実数は 0 として受け付ける（桁溢れだけを拒否する）。
	status = {};
	result = callProviderTool(link, mustFind(listings, "my-demo.look.at"),
	                          must(R"({"at":{"x":1e-400,"y":-2.5e2},"turn":1.0})"), status);
	CHECK(status.code == ErrorCode::None);
	CHECK_EQ(result, must(R"({"return":{"x":1,"y":-248},"out":{"turn":2}})"));

	// 引数も戻り値も無いルーチンは {}。
	status = {};
	result = callProviderTool(link, mustFind(listings, "my-demo.plain"), Json::object(), status);
	CHECK(status.code == ErrorCode::None);
	CHECK_EQ(result, Json::object());
}

TEST(InteropReadsStatusFromTheReturnValue) {
	FakeCatalog catalog;
	catalog.sources = {ProviderSource{
	    "p",
	    R"({"format":1,"tools":[{"name":"check","description":"","routine":"P_Check",)"
	    R"("params":[{"name":"fail","type":"kBooleanArgType"}],)"
	    R"("return":{"type":"kStringArgType","role":"status"}}]})",
	    ""}};
	std::vector<ProviderListing> listings = listProviders(catalog);
	FakeLink link;
	link.add("P_Check",
	         [](std::vector<ArgValue> &args, std::optional<ArgValue> &result) {
		         if (result) {
			         result->text = args.at(0).boolean
					                    ? R"({"ok":false,"code":"internal","error":"だめ"})"
					                    : R"({"ok":true})";
		         }
		         return CallOutcome::Called;
	         },
	         true, {16, 18});
	// 成否を返す戻り値は結果に含めない。
	ToolStatus status;
	Json result =
	    callProviderTool(link, mustFind(listings, "p.check"), must(R"({"fail":false})"), status);
	CHECK(status.code == ErrorCode::None);
	CHECK_EQ(result, Json::object());
	status = {};
	callProviderTool(link, mustFind(listings, "p.check"), must(R"({"fail":true})"), status);
	CHECK(status.code == ErrorCode::Internal);
	CHECK_EQ(status.message, std::string("だめ"));
	CHECK(status.detail.isNull());
}

TEST(InteropPassesColors) {
	FakeCatalog catalog;
	catalog.sources = {
	    ProviderSource{"p",
		               R"({"format":1,"tools":[{"name":"tint","description":"","routine":"P_Tint",)"
		               R"("params":[{"name":"index","type":"kColorArgType"},)"
		               R"({"name":"rgb","type":"kRGBColorRecArgType"},)"
		               R"({"name":"mixed","type":"kRGBColorRecVarArgType"}],)"
		               R"("return":{"type":"kColorArgType"}}]})",
		               ""}};
	std::vector<ProviderListing> listings = listProviders(catalog);
	const ProviderTool &tint = mustFind(listings, "p.tint");
	CHECK_EQ(tint.inputSchema.find("properties")->find("rgb")->find("required")->items().size(),
	         std::size_t{3});
	FakeLink link;
	link.add("P_Tint",
	         [](std::vector<ArgValue> &args, std::optional<ArgValue> &result) {
		         args.at(2).red = args.at(1).red + 1;
		         args.at(2).green = args.at(1).green + 1;
		         args.at(2).blue = args.at(1).blue + 1;
		         if (result) {
			         result->integer = args.at(0).integer + 1;
		         }
		         return CallOutcome::Called;
	         },
	         true, {27, 34, 35, 27});
	ToolStatus status;
	Json result = callProviderTool(
	    link, tint, must(R"({"index":5,"rgb":{"red":65535,"green":32768,"blue":0}})"), status);
	CHECK(status.code == ErrorCode::None);
	CHECK_EQ(result, must(R"({"return":6,"out":{"mixed":{"red":65536,"green":32769,"blue":1}}})"));
	for (const char *args : {R"({"index":32768,"rgb":{"red":0,"green":0,"blue":0}})",
	                         R"({"index":1,"rgb":{"red":0,"green":0}})",
	                         R"({"index":1,"rgb":{"red":0,"green":0,"blue":0,"alpha":0}})",
	                         R"({"index":1,"rgb":{"red":0.5,"green":0,"blue":0}})",
	                         R"({"index":1,"rgb":{"red":2147483648,"green":0,"blue":0}})",
	                         R"({"index":1,"rgb":[0,0,0]})"}) {
		status = {};
		callProviderTool(link, tint, must(args), status);
		CHECK(status.code == ErrorCode::InvalidArgs);
	}
}

TEST(InteropRejectsArguments) {
	FakeCatalog catalog;
	catalog.sources = {demoSource()};
	std::vector<ProviderListing> listings = listProviders(catalog);
	FakeLink link = demoLink();
	const char *const importArgs[] = {
	    R"({})",
	    R"({"ifc":1})",
	    R"({"ifc":"a\u0000b"})",
	    R"({"ifc":"a","scale":1.5})",
	    R"({"ifc":"a","scale":2147483648})",
	    R"({"ifc":"a","count":1})",
	    R"({"ifc":"a","status":"x"})",
	    R"({"ifc":"a","unknown":1})",
	};
	for (const char *args : importArgs) {
		ToolStatus status;
		callProviderTool(link, mustFind(listings, "my-demo.import_ifc"), must(args), status);
		CHECK(status.code == ErrorCode::InvalidArgs);
	}
	const char *const lookArgs[] = {
	    R"({"at":{"x":1},"turn":0})", R"({"at":{"x":1,"y":2,"z":3},"turn":0})",
	    R"({"at":[1,2],"turn":0})", R"({"at":{"x":1,"y":2},"turn":1e999})",
	    R"({"at":{"x":1,"y":2},"turn":true})"};
	for (const char *args : lookArgs) {
		ToolStatus status;
		callProviderTool(link, mustFind(listings, "my-demo.look.at"), must(args), status);
		CHECK(status.code == ErrorCode::InvalidArgs);
	}
	const char *const shapeArgs[] = {R"({"small":32768,"flag":true,"where":{"x":1,"y":2,"z":3}})",
	                                 R"({"small":1,"flag":1,"where":{"x":1,"y":2,"z":3}})",
	                                 R"({"small":1,"flag":true,"where":{"x":1,"y":2}})"};
	for (const char *args : shapeArgs) {
		ToolStatus status;
		callProviderTool(link, mustFind(listings, "my-demo.shapes"), must(args), status);
		CHECK(status.code == ErrorCode::InvalidArgs);
	}
	CHECK(link.calls.empty());
	// 負の値と、32 ビットの両端は受け付ける。
	for (const char *scale : {"-2147483648", "2147483647", "-0"}) {
		ToolStatus status;
		callProviderTool(link, mustFind(listings, "my-demo.import_ifc"),
		                 must(std::string(R"({"ifc":"a","scale":)") + scale + "}"), status);
		CHECK(status.code == ErrorCode::None);
	}
}

TEST(InteropReportsBrokenCalls) {
	FakeCatalog catalog;
	catalog.sources = {demoSource()};
	std::vector<ProviderListing> listings = listProviders(catalog);
	const ProviderTool &import = mustFind(listings, "my-demo.import_ifc");

	// 登録されていない。
	FakeLink absent;
	ToolStatus status;
	callProviderTool(absent, import, must(R"({"ifc":"a"})"), status);
	CHECK(status.code == ErrorCode::Internal);
	CHECK_EQ(reasonOf(status), std::string("provider_unavailable"));
	CHECK(absent.calls.empty());

	// 登録されているが、呼び出せない（CallPluginLibrary が false）。
	FakeLink unreachable;
	unreachable.registrations.emplace_back("Demo_Import",
	                                       RegisteredRoutine{true, {18, 3, 4, 19, 16}});
	status = {};
	callProviderTool(unreachable, import, must(R"({"ifc":"a"})"), status);
	CHECK_EQ(reasonOf(status), std::string("provider_unavailable"));
	CHECK_EQ(unreachable.calls.size(), std::size_t{1});

	// 登録されたシグネチャが記述と異なる・同じ名前が他にも登録されている場合は呼ばない。
	const RegisteredRoutine mismatches[] = {{false, {18, 3, 4, 19, 16}},
	                                        {true, {18, 3, 4, 19}},
	                                        {true, {18, 5, 4, 19, 16}},
	                                        {true, {18, 3, 4, 19, 18}},
	                                        {true, {}},
	                                        {false, {18, 3, 4, 19}}};
	for (const RegisteredRoutine &registration : mismatches) {
		FakeLink link;
		link.registrations.emplace_back("Demo_Import", registration);
		link.routines["Demo_Import"] = demoImport;
		status = {};
		callProviderTool(link, import, must(R"({"ifc":"a"})"), status);
		CHECK(status.code == ErrorCode::Internal);
		CHECK_EQ(reasonOf(status), std::string("provider_mismatch"));
		CHECK(link.calls.empty());
	}
	// SDKOnly（2）・NemetschekOnly（-1）で登録したルーチンは CallPluginLibrary から呼べない。
	// VSOnly（1）は呼べる。
	for (int scope : {2, -1, 1}) {
		FakeLink link;
		link.add("Demo_Import", demoImport, true, {18, 3, 4, 19, 16});
		link.registrations.front().second.scope = scope;
		status = {};
		callProviderTool(link, import, must(R"({"ifc":"a"})"), status);
		if (scope == 1) {
			CHECK(status.code == ErrorCode::None);
			CHECK_EQ(link.calls.size(), std::size_t{1});
		} else {
			CHECK_EQ(reasonOf(status), std::string("provider_mismatch"));
			CHECK(status.message.find("fScope " + std::to_string(scope)) != std::string::npos);
			CHECK(link.calls.empty());
		}
	}
	FakeLink twice = demoLink();
	twice.registrations.emplace_back("DEMO_IMPORT", RegisteredRoutine{true, {18, 3, 4, 19, 16}});
	status = {};
	callProviderTool(twice, import, must(R"({"ifc":"a"})"), status);
	CHECK_EQ(reasonOf(status), std::string("provider_mismatch"));
	CHECK(twice.calls.empty());

	FakeLink wrong;
	wrong.add("Demo_Import", wrongType, true, {18, 3, 4, 19, 16});
	status = {};
	callProviderTool(wrong, import, must(R"({"ifc":"a"})"), status);
	CHECK_EQ(reasonOf(status), std::string("provider_invalid_response"));

	// 成否の出力が規約に適合しない。
	for (auto routine : std::initializer_list<FakeLink::Routine>{
	         [](std::vector<ArgValue> &args, std::optional<ArgValue> &) {
		         args.at(3).text = "";
		         return CallOutcome::Called;
	         },
	         [](std::vector<ArgValue> &args, std::optional<ArgValue> &) {
		         args.at(3).text = R"({"ok":false,"code":"busy","error":"x"})";
		         return CallOutcome::Called;
	         },
	         [](std::vector<ArgValue> &args, std::optional<ArgValue> &) {
		         args.at(3).text = R"({"ok":false,"code":"internal"})";
		         return CallOutcome::Called;
	         },
	         [](std::vector<ArgValue> &args, std::optional<ArgValue> &) {
		         args.at(3).text = R"({"ok":false,"code":"internal","error":"x","detail":[]})";
		         return CallOutcome::Called;
	         }}) {
		FakeLink link;
		link.add("Demo_Import", routine, true, {18, 3, 4, 19, 16});
		status = {};
		callProviderTool(link, import, must(R"({"ifc":"a"})"), status);
		CHECK(status.code == ErrorCode::Internal);
		CHECK_EQ(reasonOf(status), std::string("provider_invalid_response"));
	}
}

TEST(InteropDirectoryCatalog) {
	TempDir dir;
	auto write = [&](const std::string &path, const std::string &text) {
		std::filesystem::create_directories(std::filesystem::path(path).parent_path());
		std::ofstream(path, std::ios::binary) << text;
	};
	// 記録と記述の両方があるフォルダのみ。名前が綴りを満たさないフォルダは読まない。
	write(dir.sub("b-plugin/vw2026-install.json"), "{}");
	write(dir.sub("b-plugin/cli-tools.json"), "B");
	write(dir.sub("a/vw2025-install.json"), "{}");
	write(dir.sub("a/cli-tools.json"), "A");
	write(dir.sub("cli/vw2026-install.json"), "{}");
	write(dir.sub("manual/cli-tools.json"), "M");
	write(dir.sub("Upper/vw2026-install.json"), "{}");
	write(dir.sub("Upper/cli-tools.json"), "U");
	DirectoryCatalog catalog(dir.utf8Path());
	std::vector<ProviderSource> sources = catalog.load();
	REQUIRE(sources.size() == 2);
	CHECK_EQ(sources[0].name, std::string("a"));
	CHECK_EQ(sources[0].text.value_or(""), std::string("A"));
	CHECK_EQ(sources[1].name, std::string("b-plugin"));

	// 大きすぎる記述は読まない。
	write(dir.sub("a/cli-tools.json"), std::string(VwCli::core::kMaxToolsFileBytes + 1, ' '));
	sources = catalog.load();
	CHECK(!sources[0].text);
	CHECK(!sources[0].error.empty());

	CHECK(DirectoryCatalog(dir.sub("none")).load().empty());
}

TEST(InteropServes) {
	TempDir dir;
	Server server(dir.utf8Path());
	Caller caller(dir);
	FakeCatalog catalog;
	catalog.sources = {demoSource(), ProviderSource{"broken", "x", ""}};
	FakeLink link = demoLink();
	Providers providers{&catalog, &link};
	auto serve = [&](VwCli::core::Activity activity = VwCli::core::Activity::Idle) {
		server.serve(kTools, kNow, activity, {}, providers);
	};

	caller.put("a", R"({"tool":"@tools"})");
	serve();
	Json listed = caller.result("a");
	std::vector<std::string> names;
	for (const Json &tool : listed.find("tools")->items()) {
		names.push_back(tool.find("name")->asString());
	}
	CHECK_EQ(names, (std::vector<std::string>{"own", "my-demo.import_ifc", "my-demo.look.at",
	                                          "my-demo.plain", "my-demo.shapes"}));
	const Json &states = *listed.find("providers");
	REQUIRE(states.items().size() == 2);
	CHECK_EQ(states.items()[0].find("state")->asString(), std::string("listed"));
	CHECK_EQ(states.items()[0].find("skipped")->items().size(), std::size_t{2});
	CHECK_EQ(states.items()[1].find("state")->asString(), std::string("invalid"));
	CHECK(states.items()[1].find("error") != nullptr);

	// 終了の依頼の最中も、記述を読んで掲載する（SDK を呼び出さない）。
	caller.put("b", R"({"tool":"@tools"})");
	serve(VwCli::core::Activity::Quitting);
	CHECK(caller.result("b").find("providers") != nullptr);

	// 本プラグインのツールだけを呼ぶ要求では、記述を読まない。
	catalog.loads = 0;
	caller.put("c", R"({"tool":"own"})");
	serve();
	CHECK(caller.ok("c"));
	CHECK_EQ(catalog.loads, 0);

	// 種類 read は占有と照合しない。
	caller.put("d", R"({"tool":"my-demo.look.at","args":{"at":{"x":0,"y":0},"turn":1}})");
	serve();
	CHECK_EQ(caller.result("d"), must(R"({"return":{"x":1,"y":2},"out":{"turn":2}})"));

	// 種類 write は占有の中でのみ。
	caller.put("e", R"({"tool":"my-demo.import_ifc","args":{"ifc":"a"}})");
	serve();
	CHECK_EQ(caller.code("e"), std::string("no_session"));
	caller.put("s", R"({"tool":"@session_start"})");
	serve();
	std::string session = caller.session("s");
	caller.put("f", R"({"tool":"my-demo.import_ifc","args":{"ifc":"a"},"session":")" + session +
	                    R"("})");
	serve();
	CHECK_EQ(caller.result("f"), must(R"({"return":true,"out":{"count":200}})"));
	caller.put("g", R"({"tool":"my-demo.import_ifc","args":{"ifc":"missing.ifc"},"session":")" +
	                    session + R"("})");
	serve();
	CHECK_EQ(caller.code("g"), std::string("invalid_args"));
	CHECK_EQ(caller.member("g", "detail"), must(R"({"reason":"ifc_missing"})"));

	// 終了の依頼の最中は、占有と照合した後に busy（本プラグインのツールと同じ順）。
	link.calls.clear();
	caller.put("h", R"({"tool":"my-demo.look.at","args":{"at":{"x":0,"y":0},"turn":1}})");
	serve(VwCli::core::Activity::Quitting);
	CHECK_EQ(caller.code("h"), std::string("busy"));
	caller.put("i", R"({"tool":"my-demo.import_ifc","args":{"ifc":"a"}})");
	serve(VwCli::core::Activity::Quitting);
	CHECK_EQ(caller.code("i"), std::string("occupied"));
	CHECK(link.calls.empty());

	// 掲載しないもの・知らない提供者は unknown_tool。
	const char *const unknown[] = {"my-demo.later", "my-demo.tint", "broken.x", "nope.x",
	                               "my-demo"};
	for (std::size_t i = 0; i < std::size(unknown); ++i) {
		std::string id = "u" + std::to_string(i);
		caller.put(id, std::string(R"({"tool":")") + unknown[i] + R"("})");
		serve();
		CHECK_EQ(caller.code(id), std::string("unknown_tool"));
	}

	// ルーチンの呼び出しの例外は internal。
	link.throws = true;
	caller.put("x", R"({"tool":"my-demo.look.at","args":{"at":{"x":0,"y":0},"turn":1}})");
	serve();
	CHECK_EQ(caller.code("x"), std::string("internal"));

	// 提供者を扱わない場合は providers を含めない（通信規則のフィクスチャと同じ結果）。
	caller.put("z", R"({"tool":"@tools"})");
	server.serve(kTools, kNow);
	CHECK(caller.result("z").find("providers") == nullptr);
}

// ルーチンの呼び出し口が無い（SDK に依存する部分を実装する前の）場合は、掲載のみを行う。
TEST(InteropListsWithoutLink) {
	TempDir dir;
	Server server(dir.utf8Path());
	Caller caller(dir);
	FakeCatalog catalog;
	catalog.sources = {demoSource()};
	Providers providers{&catalog, nullptr};
	caller.put("a", R"({"tool":"@tools"})");
	server.serve(kTools, kNow, VwCli::core::Activity::Idle, {}, providers);
	CHECK_EQ(caller.result("a").find("tools")->items().size(), std::size_t{5});
	caller.put("b", R"({"tool":"my-demo.plain"})");
	caller.put("s", R"({"tool":"@session_start"})");
	server.serve(kTools, kNow, VwCli::core::Activity::Idle, {}, providers);
	CHECK_EQ(caller.code("b"), std::string("no_session"));
	caller.put("c", R"({"tool":"my-demo.look.at"})");
	server.serve(kTools, kNow, VwCli::core::Activity::Idle, {}, providers);
	CHECK_EQ(caller.code("c"), std::string("internal"));
	CHECK_EQ(caller.member("c", "detail"), must(R"({"reason":"provider_unavailable"})"));
}
