#pragma once

// 他のプラグイン（提供者）のツール（docs/plugin/interop.md）。SDK に依存しない。提供者の呼び出し
// （ISDK::CallPluginLibrary）は ProviderLink で受け取るため、擬似の提供者で無 SDK
// のテストができる。
//
// 提供者は、提供者の名前ごとにルーチンを 1 つ（VwCli_<提供者>）登録し、要求の JSON のテキストを
// 受け取って応答の JSON のテキストを返す。ツールの一覧も同じルーチンに予約の名前 @tools で
// 問い合わせる（ルーチンを列挙する手段が SDK に無いため。Findings「Plug-in Interop」）。

#include "core/Json.h"
#include "core/Serve.h"

#include <optional>
#include <span>
#include <string>
#include <string_view>
#include <utility>
#include <vector>

namespace VwCli::core {

// kProviders は提供者の一覧（docs/plugin/interop.md「提供者の一覧」）。@tools はここに記述した
// 提供者のみに問い合わせ、<提供者>.<名前> の呼び出しもここに記述した提供者のみを対象とする
// （ルーチンを列挙する手段が無いので、問い合わせる相手は名前で決めておく）。綴りは
// [a-z0-9_]+（ツールの名前の 1 段。テストが検証する）。
inline constexpr std::string_view kProviders[] = {"structure"};

// kRoutinePrefix は提供者が登録するルーチンの名前の接頭辞。ルーチンの名前は kRoutinePrefix
// に提供者の
// 名前を続けたもの。規約の互換でない変更は、接頭辞を変更して行う（docs/plugin/interop.md「互換性」）。
inline constexpr std::string_view kRoutinePrefix = "VwCli_";

// kProviderTools は、提供者にツールの一覧を問い合わせる要求の tool（通信規則の @tools
// と同じ綴り）。
inline constexpr std::string_view kProviderTools = "@tools";

// ProviderLink は提供者のルーチンの呼び出し口。SDK の CallPluginLibrary で実装する。
class ProviderLink {
public:
	virtual ~ProviderLink() = default;

	// call はルーチン routine を、要求 request（UTF-8 の JSON
	// のテキスト）で呼び出し、結果の文字列を
	// 返す。呼び出せなかった（ルーチンが登録されていない・結果が文字列でない）場合は空。
	virtual std::optional<std::string> call(const std::string &routine,
	                                        const std::string &request) = 0;
};

// validProviderName は提供者の名前の綴り（[a-z0-9_]+）を満たすか。
bool validProviderName(std::string_view name);

// validToolName
// はツールの名前の綴り（[a-z0-9_]+(\.[a-z0-9_]+)*。通信規則「予約ツール」）を満たすか。
bool validToolName(std::string_view name);

// routineName は提供者のルーチンの名前（VwCli_<提供者>）。
std::string routineName(std::string_view provider);

// ProviderTool は提供者が返したツールの一覧の 1 行。name は提供者の中の名前（<提供者>.
// を含まない）。
struct ProviderTool {
	std::string name;
	std::string description;
	Json inputSchema;
	ToolKind kind = ToolKind::Write;
};

// ProviderState は提供者に一覧を問い合わせた結果（@tools の providers の state）。
enum class ProviderState {
	// 一覧を返した。
	Listed,
	// ルーチンを呼び出せなかった（提供者がインストールされていない・規約に対応していない）。
	Absent,
	// 一覧が規約に適合しない（提供者の不具合）。そのツールは掲載せず、呼び出せない。
	Invalid,
	// 終了の依頼の最中なので問い合わせなかった（@tools は SDK を呼び出さずに応答する）。
	Busy,
};

std::string_view providerStateName(ProviderState state);

struct ProviderListing {
	ProviderState state = ProviderState::Absent;
	// Invalid の理由（日本語）。
	std::string error;
	// Listed の場合の一覧。kind が read・write・app 以外のツールは含めない。
	std::vector<ProviderTool> tools;
};

// listProvider は提供者にツールの一覧を問い合わせる。例外は送出せず、Invalid として返す
// （1 つの提供者の不具合で @tools 全体を失敗させない）。
ProviderListing listProvider(ProviderLink &link, std::string_view provider);

// ProviderTarget は <提供者>.<名前> を分割したもの。
struct ProviderTarget {
	std::string_view provider;
	std::string_view tool;
};

// providerTarget は name が <提供者>.<名前> の形式で、提供者が providers に含まれれば分割して返す。
std::optional<ProviderTarget> providerTarget(std::string_view name,
                                             std::span<const std::string_view> providers);

// callProvider は提供者のツール tool を引数 args で実行する。結果と失敗は ToolFn と同じ規約で
// 返す（失敗は status に書き込む）。提供者の失敗（invalid_args・internal）は、その error と detail
// を そのまま返す。呼び出せない・応答が規約に適合しない場合は internal で、detail の reason は
// provider_unavailable・provider_invalid_response。
Json callProvider(ProviderLink &link, std::string_view provider, std::string_view tool,
                  const Json &args, ToolStatus &status);

}
