#include "TestSupport.h"

#include "core/Ping.h"
#include "core/Protocol.h"

#include <optional>
#include <string>
#include <string_view>

// ツール ping の内 SDK に依存しない部分（docs/plugin/tools.md「ping」）。

using VwCli::core::ErrorCode;
using VwCli::core::Json;
using VwCli::core::PingFacts;
using VwCli::core::ToolContext;
using VwCli::core::ToolStatus;
using VwCli::test::must;

// ping は図面も Vectorworks も変更しないため、占有なしで呼び出せる種類 read で登録する（ツールの
// 一覧の種類）。
static_assert(VwCli::core::kPingSpec.kind == VwCli::core::ToolKind::Read);
static_assert(VwCli::core::kPingSpec.name == VwCli::core::protocol::kToolPing);

namespace {

// pingText は ping の結果のテキスト。protocol は通信規則の版から構築する（版を上げても
// ping を変更していなければ失敗しないように）。rest は pid の後ろ（session 以降）。
std::string pingText(std::string_view rest) {
	return R"({"version":"abc1234","branch":"main","protocol":)" +
	       std::to_string(VwCli::core::protocol::kVersion) + R"(,"pid":4242,)" + std::string(rest);
}

PingFacts facts(std::optional<std::string> layer) {
	return PingFacts{"abc1234", "main", 4242, std::move(layer)};
}

}

TEST(PingReportsTheCurrentLayer) {
	ToolStatus status;
	Json result = VwCli::core::ping(Json::object(), ToolContext{false, {}}, facts("1F"), status);
	CHECK(status.code == ErrorCode::None);
	CHECK_EQ(
	    result,
	    must(pingText(
	        R"("session":false,"started":false,"notification_registered":false,"document_open":true,"current_layer":"1F"})")));
}

TEST(PingWithoutADocumentHasNoLayer) {
	ToolStatus status;
	Json result =
	    VwCli::core::ping(Json::object(), ToolContext{true, {}}, facts(std::nullopt), status);
	CHECK(status.code == ErrorCode::None);
	CHECK_EQ(
	    result,
	    must(pingText(
	        R"("session":true,"started":false,"notification_registered":false,"document_open":false,"current_layer":null})")));
}

// 名前の空のレイヤも図面が開いている（null ではなく空の文字列）。
TEST(PingKeepsAnEmptyLayerName) {
	ToolStatus status;
	Json result = VwCli::core::ping(Json::object(), ToolContext{false, {}}, facts(""), status);
	REQUIRE(result.isObject());
	CHECK_EQ(*result.find("document_open"), Json::boolean(true));
	CHECK_EQ(*result.find("current_layer"), Json::string(""));
}

// 版の表示は記述した順に並ぶ（docs/plugin/tools.md「ping」の例と同じ順）。
TEST(PingWritesTheFieldsInTheDocumentedOrder) {
	ToolStatus status;
	Json result = VwCli::core::ping(Json::object(), ToolContext{false, {}}, facts("1F"), status);
	CHECK_EQ(
	    result.dump(),
	    pingText(
	        R"("session":false,"started":false,"notification_registered":false,"document_open":true,"current_layer":"1F"})"));
}

TEST(PingRejectsUnknownArguments) {
	ToolStatus status;
	Json result =
	    VwCli::core::ping(must(R"({"verbose":true})"), ToolContext{false, {}}, facts("1F"), status);
	CHECK(status.code == ErrorCode::InvalidArgs);
	// 文言は他のツールと同じ args::Reader の形式（docs/plugin/tools.md「共通の規則」）。
	CHECK_EQ(status.message, std::string("ping の引数が誤っています: 未知の引数 verbose"));
	CHECK(result.isNull());
}

// started は起動を終えたか（最初の kNotifyBeforePendingUpdate。docs/plugin/tools.md「ping」）。
// 起動の途中も応答し、呼び出し元は偽の間「開発元不明のプラグイン」のダイアログなどを待機する。
TEST(PingReportsWhetherVectorworksHasStarted) {
	ToolStatus status;
	VwCli::core::Startup started{true, true};
	Json result =
	    VwCli::core::ping(Json::object(), ToolContext{false, started}, facts("1F"), status);
	REQUIRE(result.isObject());
	CHECK_EQ(*result.find("started"), Json::boolean(true));
	VwCli::core::Startup starting{false, true};
	result = VwCli::core::ping(Json::object(), ToolContext{false, starting}, facts("1F"), status);
	REQUIRE(result.isObject());
	CHECK_EQ(*result.find("started"), Json::boolean(false));
	CHECK_EQ(*result.find("notification_registered"), Json::boolean(true));
	// 通知を登録できていなければ started は立たない（quit の detail と同じく呼び出し元に示す）。
	VwCli::core::Startup unregistered{false, false};
	result =
	    VwCli::core::ping(Json::object(), ToolContext{false, unregistered}, facts("1F"), status);
	REQUIRE(result.isObject());
	CHECK_EQ(*result.find("notification_registered"), Json::boolean(false));
}
