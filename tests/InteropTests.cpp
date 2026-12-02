#include "TestSupport.h"

#include "core/Interop.h"
#include "core/Protocol.h"
#include "core/Serve.h"

#include <filesystem>
#include <iterator>
#include <map>
#include <optional>
#include <stdexcept>
#include <string>
#include <string_view>
#include <vector>

// 他のプラグイン（提供者）のツール（docs/plugin/interop.md）。提供者は擬似の ProviderLink
// で模倣する。

using VwCli::core::callProvider;
using VwCli::core::ErrorCode;
using VwCli::core::Json;
using VwCli::core::kProviders;
using VwCli::core::listProvider;
using VwCli::core::ProviderLink;
using VwCli::core::Providers;
using VwCli::core::ProviderState;
using VwCli::core::providerTarget;
using VwCli::core::routineName;
using VwCli::core::Server;
using VwCli::core::Tool;
using VwCli::core::ToolContext;
using VwCli::core::ToolKind;
using VwCli::core::ToolStatus;
using VwCli::core::validProviderName;
using VwCli::core::validToolName;
using VwCli::test::Caller;
using VwCli::test::kNow;
using VwCli::test::must;
using VwCli::test::reasonOf;
using VwCli::test::TempDir;

namespace {

// FakeLink は提供者を模倣する。ルーチンごとに、要求の tool から応答のテキストを決める。登録されて
// いないルーチンは呼び出せない（CallPluginLibrary が false を返す）。
class FakeLink : public ProviderLink {
public:
	// answers[routine][tool] が応答。tool が無ければ "*" を使用する。
	std::map<std::string, std::map<std::string, std::string>> answers;
	// 受け取った要求（ルーチンと要求のテキスト）。
	std::vector<std::pair<std::string, std::string>> calls;
	bool throws = false;
	// std::exception から派生しない例外を送出する（catch (...) の確認）。
	bool throwsInt = false;
	// この tool の要求でのみ例外を送出する（空なら送出しない）。
	std::string throwsFor;

	std::optional<std::string> call(const std::string &routine,
	                                const std::string &request) override {
		calls.emplace_back(routine, request);
		std::optional<Json> json = Json::parse(request, 64);
		std::string tool = json && json->find("tool") ? json->find("tool")->asString() : "";
		if (throwsInt) {
			// NOLINTNEXTLINE(bugprone-std-exception-baseclass)
			throw 42;
		}
		if (throws || (!throwsFor.empty() && tool == throwsFor)) {
			throw std::runtime_error("壊れた");
		}
		auto provider = answers.find(routine);
		if (provider == answers.end()) {
			return std::nullopt;
		}
		auto answer = provider->second.find(tool);
		if (answer == provider->second.end()) {
			answer = provider->second.find("*");
		}
		if (answer == provider->second.end()) {
			return std::nullopt;
		}
		return answer->second;
	}
};

constexpr std::string_view kNames[] = {"demo", "gone"};

const char *const kDemoTools =
    R"({"ok":true,"result":{"tools":[)"
    R"({"name":"look","description":"読む","inputSchema":{"type":"object"},"kind":"read"},)"
    R"({"name":"draw","description":"描く","inputSchema":{"type":"object"}},)"
    R"({"name":"paint","description":"塗る","inputSchema":{},"kind":"write"},)"
    R"({"name":"open","description":"開く","inputSchema":{},"kind":"app"},)"
    R"({"name":"future","description":"未来","inputSchema":{},"kind":"later"}]}})";

FakeLink demoLink() {
	FakeLink link;
	link.answers["VwCli_demo"]["@tools"] = kDemoTools;
	link.answers["VwCli_demo"]["look"] = R"({"ok":true,"result":{"seen":1}})";
	link.answers["VwCli_demo"]["draw"] = R"({"ok":true,"result":{"drawn":2}})";
	return link;
}

Json own(const Json &, const ToolContext &, ToolStatus &) { return Json::object(); }

const Tool kTools[] = {{{"own", "自身", "{}", ToolKind::Read}, own}};

std::string startSession(Server &server, Caller &caller, Providers providers) {
	caller.put("s", R"({"tool":"@session_start"})");
	server.serve(kTools, kNow, VwCli::core::Activity::Idle, {}, providers);
	return caller.session("s");
}

}

TEST(InteropNames) {
	CHECK(validProviderName("structure"));
	CHECK(validProviderName("a_1"));
	CHECK(!validProviderName(""));
	CHECK(!validProviderName("A"));
	CHECK(!validProviderName("a.b"));
	CHECK(!validProviderName("a-b"));
	CHECK(validToolName("a.b_c.d"));
	CHECK(!validToolName("a..b"));
	CHECK(!validToolName(".a"));
	CHECK(!validToolName("a."));
	CHECK(!validToolName("@tools"));
	CHECK_EQ(routineName("structure"), std::string("VwCli_structure"));
	// 提供者の一覧の綴りは、ツールの名前の 1 段（通信規則「予約ツール」）。
	for (std::string_view provider : kProviders) {
		CHECK(validProviderName(provider));
	}
}

TEST(InteropProviderTarget) {
	auto target = providerTarget("demo.a.b", kNames);
	CHECK(target.has_value());
	if (target) {
		CHECK_EQ(target->provider, std::string_view("demo"));
		CHECK_EQ(target->tool, std::string_view("a.b"));
	}
	CHECK(!providerTarget("other.a", kNames));
	CHECK(!providerTarget("demo", kNames));
	CHECK(!providerTarget("demo.", kNames));
	CHECK(!providerTarget("demo.A", kNames));
}

TEST(InteropListProvider) {
	FakeLink link = demoLink();
	auto listing = listProvider(link, "demo");
	CHECK(listing.state == ProviderState::Listed);
	// kind の無いものは write、未知の kind のものは掲載しない。
	CHECK_EQ(listing.tools.size(), std::size_t{4});
	if (listing.tools.size() == 4) {
		CHECK_EQ(listing.tools[0].name, std::string("look"));
		CHECK(listing.tools[0].kind == ToolKind::Read);
		CHECK(listing.tools[1].kind == ToolKind::Write);
		CHECK(listing.tools[2].kind == ToolKind::Write);
		CHECK(listing.tools[3].kind == ToolKind::App);
	}
	CHECK_EQ(link.calls.at(0).first, std::string("VwCli_demo"));
	CHECK_EQ(must(link.calls.at(0).second), must(R"({"tool":"@tools"})"));

	CHECK(listProvider(link, "gone").state == ProviderState::Absent);
	link.throws = true;
	CHECK(listProvider(link, "demo").state == ProviderState::Invalid);
	link.throws = false;
	link.throwsInt = true;
	CHECK(listProvider(link, "demo").state == ProviderState::Invalid);
}

TEST(InteropListProviderRejectsInvalidLists) {
	const char *const cases[] = {
	    "not json",
	    "[]",
	    R"({"ok":"yes"})",
	    R"({"ok":true})",
	    R"({"ok":true,"result":{}})",
	    R"({"ok":true,"result":{"tools":{}}})",
	    R"({"ok":true,"result":{"tools":[{"description":"","inputSchema":{}}]}})",
	    R"({"ok":true,"result":{"tools":[{"name":"A","description":"","inputSchema":{}}]}})",
	    R"({"ok":true,"result":{"tools":[{"name":"a","inputSchema":{}}]}})",
	    R"({"ok":true,"result":{"tools":[{"name":"a","description":""}]}})",
	    R"({"ok":true,"result":{"tools":[{"name":"a","description":"","inputSchema":{},"kind":1}]}})",
	    (R"({"ok":true,"result":{"tools":[{"name":"a","description":"","inputSchema":{}},)"
		 R"({"name":"a","description":"","inputSchema":{}}]}})"),
	    R"({"ok":false,"code":"internal","error":"だめ"})",
	};
	for (const char *answer : cases) {
		FakeLink link;
		link.answers["VwCli_demo"]["@tools"] = answer;
		auto listing = listProvider(link, "demo");
		CHECK(listing.state == ProviderState::Invalid);
		CHECK(!listing.error.empty());
		CHECK(listing.tools.empty());
	}
}

TEST(InteropCallProvider) {
	FakeLink link = demoLink();
	ToolStatus status;
	Json result = callProvider(link, "demo", "look", must(R"({"x":1})"), status);
	CHECK(status.code == ErrorCode::None);
	CHECK_EQ(result, must(R"({"seen":1})"));
	CHECK_EQ(must(link.calls.back().second), must(R"({"tool":"look","args":{"x":1}})"));

	// 提供者の失敗は error と detail をそのまま返す。
	link.answers["VwCli_demo"]["look"] =
	    R"({"ok":false,"code":"invalid_args","error":"ifc がありません","detail":{"reason":"r"}})";
	status = {};
	callProvider(link, "demo", "look", Json::object(), status);
	CHECK(status.code == ErrorCode::InvalidArgs);
	CHECK_EQ(status.message, std::string("ifc がありません"));
	CHECK_EQ(reasonOf(status), std::string("r"));

	link.answers["VwCli_demo"]["look"] = R"({"ok":false,"code":"internal","error":"失敗"})";
	status = {};
	callProvider(link, "demo", "look", Json::object(), status);
	CHECK(status.code == ErrorCode::Internal);
	CHECK(status.detail.isNull());

	// 規約に適合しない応答と、呼び出せない提供者。
	const char *const broken[] = {"", R"({"ok":true,"result":[]})",
	                              R"({"ok":false,"code":"busy","error":"x"})",
	                              R"({"ok":false,"code":"internal"})",
	                              R"({"ok":false,"code":"internal","error":"x","detail":null})"};
	for (const char *answer : broken) {
		link.answers["VwCli_demo"]["look"] = answer;
		status = {};
		callProvider(link, "demo", "look", Json::object(), status);
		CHECK(status.code == ErrorCode::Internal);
		CHECK_EQ(reasonOf(status), std::string("provider_invalid_response"));
	}
	status = {};
	callProvider(link, "gone", "look", Json::object(), status);
	CHECK(status.code == ErrorCode::Internal);
	CHECK_EQ(reasonOf(status), std::string("provider_unavailable"));
}

TEST(InteropToolsListsProviders) {
	TempDir dir;
	Server server(dir.utf8Path());
	Caller caller(dir);
	FakeLink link = demoLink();
	Providers providers{kNames, &link};

	caller.put("a", R"({"tool":"@tools"})");
	server.serve(kTools, kNow, VwCli::core::Activity::Idle, {}, providers);
	Json result = caller.result("a");
	CHECK_EQ(
	    *result.find("tools"),
	    must(
	        R"([{"name":"own","description":"自身","inputSchema":{},"kind":"read"},)"
	        R"({"name":"demo.look","description":"読む","inputSchema":{"type":"object"},"kind":"read"},)"
	        R"({"name":"demo.draw","description":"描く","inputSchema":{"type":"object"},"kind":"write"},)"
	        R"({"name":"demo.paint","description":"塗る","inputSchema":{},"kind":"write"},)"
	        R"({"name":"demo.open","description":"開く","inputSchema":{},"kind":"app"}])"));
	CHECK_EQ(*result.find("providers"),
	         must(R"([{"name":"demo","state":"listed"},{"name":"gone","state":"absent"}])"));

	// 終了の依頼の最中は提供者を呼び出さない。
	link.calls.clear();
	caller.put("b", R"({"tool":"@tools"})");
	server.serve(kTools, kNow, VwCli::core::Activity::Quitting, {}, providers);
	CHECK(link.calls.empty());
	CHECK_EQ(*caller.result("b").find("providers"),
	         must(R"([{"name":"demo","state":"busy"},{"name":"gone","state":"busy"}])"));

	// 不正な一覧は掲載せず、理由を示す。
	link.answers["VwCli_demo"]["@tools"] = "[]";
	caller.put("c", R"({"tool":"@tools"})");
	server.serve(kTools, kNow, VwCli::core::Activity::Idle, {}, providers);
	Json invalid = caller.result("c");
	CHECK_EQ(invalid.find("tools")->items().size(), std::size_t{1});
	const Json &state = invalid.find("providers")->items().at(0);
	CHECK_EQ(state.find("state")->asString(), std::string("invalid"));
	CHECK(state.find("error") != nullptr);

	// 提供者を扱わない場合は providers を含めない（通信規則のフィクスチャと同じ結果）。
	caller.put("d", R"({"tool":"@tools"})");
	server.serve(kTools, kNow);
	CHECK(caller.result("d").find("providers") == nullptr);
}

TEST(InteropCallsProviderTools) {
	TempDir dir;
	Server server(dir.utf8Path());
	Caller caller(dir);
	FakeLink link = demoLink();
	Providers providers{kNames, &link};
	auto serve = [&](VwCli::core::Activity activity = VwCli::core::Activity::Idle) {
		server.serve(kTools, kNow, activity, {}, providers);
	};

	// 種類 read は占有と照合しない。
	caller.put("a", R"({"tool":"demo.look","args":{"x":1}})");
	serve();
	CHECK_EQ(caller.result("a"), must(R"({"seen":1})"));
	CHECK_EQ(must(link.calls.back().second), must(R"({"tool":"look","args":{"x":1}})"));

	// 種類 write は占有の中でのみ呼び出せる。
	caller.put("b", R"({"tool":"demo.draw"})");
	serve();
	CHECK_EQ(caller.code("b"), std::string("no_session"));
	std::string session = startSession(server, caller, providers);
	caller.put("c", R"({"tool":"demo.draw","session":")" + session + R"("})");
	serve();
	CHECK_EQ(caller.result("c"), must(R"({"drawn":2})"));
	CHECK_EQ(must(link.calls.back().second), must(R"({"tool":"draw","args":{}})"));
	caller.put("d", R"({"tool":"demo.draw","session":"other"})");
	serve();
	CHECK_EQ(caller.code("d"), std::string("occupied"));

	// 一覧に無いもの・居ない提供者・一覧に無い提供者・掲載しない種類は unknown_tool。
	const char *const unknown[] = {"demo.nope", "gone.look", "other.look", "demo.future"};
	for (std::size_t i = 0; i < std::size(unknown); ++i) {
		std::string id = "e" + std::to_string(i);
		caller.put(id, std::string(R"({"tool":")") + unknown[i] + R"("})");
		serve();
		CHECK_EQ(caller.code(id), std::string("unknown_tool"));
	}

	// 終了の依頼の最中は、提供者を呼び出さずに busy で拒否する。
	link.calls.clear();
	caller.put("f", R"({"tool":"demo.look"})");
	serve(VwCli::core::Activity::Quitting);
	CHECK_EQ(caller.code("f"), std::string("busy"));
	CHECK(link.calls.empty());

	// 一覧の問い合わせの例外は不正な一覧として unknown_tool、ツールの呼び出しの例外は internal。
	link.throws = true;
	caller.put("g", R"({"tool":"demo.look"})");
	serve();
	CHECK_EQ(caller.code("g"), std::string("unknown_tool"));
	link.throws = false;
	link.throwsFor = "look";
	caller.put("g2", R"({"tool":"demo.look"})");
	serve();
	CHECK_EQ(caller.code("g2"), std::string("internal"));
	link.throwsFor.clear();
	link.answers["VwCli_demo"]["look"] = R"({"ok":false,"code":"invalid_args","error":"違う"})";
	caller.put("h", R"({"tool":"demo.look"})");
	serve();
	CHECK_EQ(caller.code("h"), std::string("invalid_args"));
	CHECK_EQ(caller.member("h", "error"), Json::string("違う"));
}
