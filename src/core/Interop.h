#pragma once

// 他のプラグイン（提供者）のツール（docs/plugin/interop.md）。SDK に依存しない。
//
// 提供者は、vw2026 install でインストールされる配布物の直下に cli-tools.json を同梱し、ツールごとに
// プラグインライブラリルーチンの名前と、引数・戻り値の型（SDK
// の定数名）を記述する。このプラグインは <Plug-Ins> の各フォルダの cli-tools.json
// を要求のたびに読み、ツールの一覧に <提供者>.<名前> で
// 掲載する（提供者の名前はフォルダの名前）。呼び出しでは JSON の引数を記述の並びに従って位置引数に
// 並べ、Vectorworks に登録されたシグネチャが記述と一致することを確かめてから
// ISDK::CallPluginLibrary で呼ぶ。登録の読み取りと CallPluginLibrary は ProviderLink で、フォルダの
// 読み取りは ProviderCatalog で受け取るため、無 SDK のテストができる。

#include "core/Json.h"
#include "core/Serve.h"

#include <cstddef>
#include <cstdint>
#include <optional>
#include <string>
#include <string_view>
#include <vector>

namespace VwCli::core {

// kToolsFile は提供者の記述のファイルの名前（<Plug-Ins>/<提供者>/cli-tools.json）。
inline constexpr std::string_view kToolsFile = "cli-tools.json";

// kInstallRecords は vw2026 install の記録のファイルの名前（docs/plugin/editions.md）。記録のある
// フォルダのみを提供者とする（vw2026 install でインストールしたもののみ）。プラグインのソースは版に
// 依らないので両方の名前を受け付ける（<Plug-Ins> は版ごとに異なり、他の版の記録は存在しない）。
inline constexpr std::string_view kInstallRecords[] = {"vw2026-install.json",
                                                       "vw2025-install.json"};

// kMaxToolsFileBytes は cli-tools.json の大きさの上限（要求の上限と同じ）。
inline constexpr std::size_t kMaxToolsFileBytes = std::size_t{1} << 20;

// kMaxRoutineArgs は位置引数の数の上限（SDK の kMaxPluginLibraryArgs。Findings「Plug-in
// Interop」）。
inline constexpr std::size_t kMaxRoutineArgs = 11;

// ArgShape は引数の型の JSON での表し方。
enum class ArgShape {
	// 16 ビットの整数（-32768〜32767）
	Integer16,
	// 32 ビットの整数
	Integer32,
	// 実数（実数・角度・距離）
	Real,
	Boolean,
	// 文字列（kString・kCharDynarray）
	String,
	// {"x","y"}（内部の値。cli のプラグインが SDK の型を組み立てる）
	Point2,
	// {"x","y","z"}
	Point3,
	// {"red","green","blue"}（各成分は 32 ビットの整数。kRGBColorRec…の colorVar）
	Rgb,
};

// ArgDirection は引数の向き（SDK の型の名前の Var・InOut）。
enum class ArgDirection {
	// 入力（呼び出し元の args から）
	In,
	// 出力（…VarArgType。結果の out へ）
	Out,
	// 入出力（…InOutArgType。args から渡し、結果の out へ）
	InOut,
};

// ArgType は cli-tools.json に記述できる型（SDK の定数名。docs/plugin/interop.md「型」）。
struct ArgType {
	std::string_view name;
	// SDK の EPluginLibraryArgType の値（MiniCadCallBacks.h）。登録されたシグネチャとの照合と、
	// CallPluginLibrary の引数テーブルの argType に使う（下記 kArgTypes）。
	int code;
	ArgShape shape;
	ArgDirection direction;
};

// kArgTypes は cli-tools.json に記述できる SDK の定数名と値（MiniCadCallBacks.h の
// EPluginLibraryArgType）。ハンドル・ポインタ・関数参照・様式は JSON から安全に作れないので
// 記述できない。kColorVarArgType は値の置き場所が SDK の中で定まらない（intValue か colorVar
// か）ので 記述できない（docs/plugin/interop.md「型」。Findings「Plug-in
// Interop」「型ごとの受け渡し」）。値は SDK を含まないので写して持ち、ProviderLink の実装
// （src/tools/Providers.cpp）が SDK の定数と一致することをコンパイル時に確かめる。
inline constexpr ArgType kArgTypes[] = {
    {"kIntegerArgType", 1, ArgShape::Integer16, ArgDirection::In},
    {"kIntegerVarArgType", 2, ArgShape::Integer16, ArgDirection::Out},
    {"kIntegerInOutArgType", 40, ArgShape::Integer16, ArgDirection::InOut},
    {"kLongArgType", 3, ArgShape::Integer32, ArgDirection::In},
    {"kLongVarArgType", 4, ArgShape::Integer32, ArgDirection::Out},
    {"kLongInOutArgType", 41, ArgShape::Integer32, ArgDirection::InOut},
    {"kRealArgType", 5, ArgShape::Real, ArgDirection::In},
    {"kRealVarArgType", 6, ArgShape::Real, ArgDirection::Out},
    {"kRealInOutArgType", 43, ArgShape::Real, ArgDirection::InOut},
    {"kAngleArgType", 7, ArgShape::Real, ArgDirection::In},
    {"kDistanceArgType", 8, ArgShape::Real, ArgDirection::In},
    {"kBooleanArgType", 16, ArgShape::Boolean, ArgDirection::In},
    {"kBooleanVarArgType", 17, ArgShape::Boolean, ArgDirection::Out},
    {"kBooleanInOutArgType", 42, ArgShape::Boolean, ArgDirection::InOut},
    {"kStringArgType", 18, ArgShape::String, ArgDirection::In},
    {"kStringVarArgType", 19, ArgShape::String, ArgDirection::Out},
    {"kStringInOutArgType", 45, ArgShape::String, ArgDirection::InOut},
    {"kCharDynarrayArgType", 22, ArgShape::String, ArgDirection::In},
    {"kCharDynarrayVarArgType", 23, ArgShape::String, ArgDirection::Out},
    {"kCharDynarrayInOutArgType", 46, ArgShape::String, ArgDirection::InOut},
    {"kPointArgType", 9, ArgShape::Point2, ArgDirection::In},
    {"kGlobalPointArgType", 10, ArgShape::Point2, ArgDirection::In},
    {"kGlobalPointVarArgType", 11, ArgShape::Point2, ArgDirection::Out},
    {"kGlobalPointInOutArgType", 47, ArgShape::Point2, ArgDirection::InOut},
    {"kPointRecArgType", 30, ArgShape::Point2, ArgDirection::In},
    {"kPointRecVarArgType", 31, ArgShape::Point2, ArgDirection::Out},
    {"k3DPointArgType", 12, ArgShape::Point3, ArgDirection::In},
    {"k3DPointVarArgType", 13, ArgShape::Point3, ArgDirection::Out},
    {"kVectorArgType", 14, ArgShape::Point3, ArgDirection::In},
    {"kVectorVarArgType", 15, ArgShape::Point3, ArgDirection::Out},
    {"kVectorInOutArgType", 48, ArgShape::Point3, ArgDirection::InOut},
    {"kPoint3DRecArgType", 32, ArgShape::Point3, ArgDirection::In},
    {"kPoint3DRecVarArgType", 33, ArgShape::Point3, ArgDirection::Out},
    {"kColorArgType", 27, ArgShape::Integer16, ArgDirection::In},
    {"kRGBColorRecArgType", 34, ArgShape::Rgb, ArgDirection::In},
    {"kRGBColorRecVarArgType", 35, ArgShape::Rgb, ArgDirection::Out},
};

// findArgType は SDK の定数名から型を返す。記述できない名前なら空。
const ArgType *findArgType(std::string_view name);

// ArgValue は位置引数・戻り値 1 つの値。type の shape に応じた欄のみを使用する。
struct ArgValue {
	const ArgType *type = nullptr;
	std::int64_t integer = 0;
	double real = 0;
	bool boolean = false;
	std::string text;
	double x = 0;
	double y = 0;
	double z = 0;
	std::int32_t red = 0;
	std::int32_t green = 0;
	std::int32_t blue = 0;
};

// CallOutcome は ProviderLink::call の結末。
enum class CallOutcome {
	// 呼び出し、出力と戻り値を書き戻した
	Called,
	// ルーチンを呼び出せなかった（CallPluginLibrary が false。提供者が読み込まれていない）
	Absent,
	// 出力か戻り値の型が記述と異なった（値は書き戻していない）
	WrongType,
};

// RegisteredRoutine は Vectorworks に登録されたルーチン 1 つのシグネチャ（IExtensionVSFunctions の
// GetFunctionHasReturnValue・GetFunctionParamType）。
struct RegisteredRoutine {
	bool hasReturn = false;
	// fParams の型（EPluginLibraryArgType の値）の並び。戻り値があれば最後の欄が戻り値の型
	// （Findings「Plug-in Interop」の【罠】）。
	std::vector<int> types;
	// 登録の範囲（GetFunctionScope。下記 kScopeUniversal）。
	int scope = 0;
};

// kScopeUniversal・kScopeVSOnly は CallPluginLibrary から呼べる登録の範囲（SDK の
// kVLIBScopeUniversal・kVLIBScopeVSOnly）。kVLIBScopeSDKOnly（2）と kVLIBScopeNemetschekOnly
// （GetFunctionScope は Sint8 なので -1 と読める）で登録したルーチンは呼べない（Findings「Plug-in
// Interop」の「呼べるかは提供側の scope 次第」。ヘッダの説明とは異なる）。
inline constexpr int kScopeUniversal = 0;
inline constexpr int kScopeVSOnly = 1;

// ProviderLink はプラグインライブラリルーチンの登録の読み取りと呼び出しの口。SDK で実装する。
class ProviderLink {
public:
	virtual ~ProviderLink() = default;

	// registered は、名前が routine と一致する（sameRoutineName）登録されたルーチンを、
	// Vectorworks が登録した順（CallPluginLibrary は先のものを呼ぶ）に全て返す。
	virtual std::vector<RegisteredRoutine> registered(const std::string &routine) = 0;

	// call はルーチン routine を呼ぶ。args は位置引数の並びで、入力と入出力には値を設定済み、
	// 出力は値が 0（文字列は空）。出力の欄も値を書き込んでから渡す（Vectorworks も SDK も出力の
	// 欄を初期化しない）。呼んだ後、出力と入出力の値と、戻り値（result に型が設定されていれば）を
	// 書き戻す。kind はツールの種類（呼び出しの後に提供者が開いたままにした undo の記録の
	// 扱いを決める）。
	virtual CallOutcome call(const std::string &routine, ToolKind kind, std::vector<ArgValue> &args,
	                         std::optional<ArgValue> &result) = 0;
};

// sameRoutineName はルーチンの名前が同じか（Vectorworks
// の照合と同じく、大文字と小文字を区別しない。 名前は validRoutineName により ASCII のみ）。
bool sameRoutineName(std::string_view a, std::string_view b);

// ProviderSource は 1 つの提供者の記述（フォルダの名前と cli-tools.json の内容）。
struct ProviderSource {
	std::string name;
	// 読み取れなかった場合は空（理由は error）。
	std::optional<std::string> text;
	std::string error;
};

// ProviderCatalog は提供者の記述の読み取り口。
class ProviderCatalog {
public:
	virtual ~ProviderCatalog() = default;

	// load は提供者の記述を名前の昇順で返す。要求のたびに呼ばれる（保持しない）。
	virtual std::vector<ProviderSource> load() = 0;
};

// DirectoryCatalog は <Plug-Ins> の各フォルダを読む。名前が提供者の名前の綴りを満たし、
// インストールの記録と cli-tools.json の両方があるフォルダを提供者とする。
class DirectoryCatalog : public ProviderCatalog {
public:
	explicit DirectoryCatalog(std::string pluginsDir) : pluginsDir_(std::move(pluginsDir)) {}
	std::vector<ProviderSource> load() override;

private:
	std::string pluginsDir_;
};

// pluginsDirOf はスプールの場所（<Plug-Ins>/cli/spool）から <Plug-Ins> を返す。導出できなければ空。
std::optional<std::string> pluginsDirOf(const std::string &spoolDir);

// validToolName はツールの名前の綴り（[a-z0-9_-]+(\.[a-z0-9_-]+)*。通信規則「予約ツール」）を
// 満たすか。
bool validToolName(std::string_view name);

// validProviderName は提供者の名前（ツールの名前の 1 段）の綴り（[a-z0-9_-]+）を満たすか。
bool validProviderName(std::string_view name);

// validRoutineName はルーチンの名前の綴り（<接頭辞>_<名前>。[A-Za-z][A-Za-z0-9]*_[A-Za-z0-9_]+）を
// 満たすか。Universal で登録したルーチンは Python の vs の属性になり、識別子でない名前は全ての
// Python のスクリプトを失敗させる（Findings「Plug-in Interop」「名前と scope の決め方」）。
bool validRoutineName(std::string_view name);

// ProviderParam は記述の引数 1 つ。
struct ProviderParam {
	std::string name;
	const ArgType *type = nullptr;
	// 省略した場合の値（入力・入出力のみ）。無ければ必須。
	std::optional<Json> fallback;
	// 成否を返す出力（"role":"status"）。
	bool status = false;
};

// ProviderTool は掲載するツール 1 つ。name は <提供者>.<名前>。
struct ProviderTool {
	std::string name;
	std::string description;
	ToolKind kind = ToolKind::Write;
	std::string routine;
	std::vector<ProviderParam> params;
	// 戻り値の型（無ければ空）。
	const ArgType *returnType = nullptr;
	// 戻り値が成否を返す（"role":"status"）。
	bool returnIsStatus = false;
	// 入力・入出力の引数から作成した JSON Schema。
	Json inputSchema;
};

// ProviderState は提供者の記述を読んだ結果（@tools の providers の state）。
enum class ProviderState {
	// 記述を読めた（掲載しなかったツールは skipped に理由を示す）
	Listed,
	// 記述を読めない・形式が規約に適合しない
	Invalid,
};

std::string_view providerStateName(ProviderState state);

// SkippedTool は掲載しなかったツールと理由。
struct SkippedTool {
	std::string name;
	std::string error;
};

struct ProviderListing {
	std::string name;
	ProviderState state = ProviderState::Listed;
	// Invalid の理由。
	std::string error;
	std::vector<ProviderTool> tools;
	std::vector<SkippedTool> skipped;
};

// listProviders は提供者の記述を読み、掲載するツールを決める。同じルーチンの名前（大文字と小文字を
// 区別しない）を記述したツールが 2 つ以上あれば、いずれも掲載しない（どちらが呼ばれるかが分からない
// ため）。
std::vector<ProviderListing> listProviders(ProviderCatalog &catalog);

// providerToolsJson は @tools に含める 1 行（name・description・inputSchema・kind）。
Json providerToolJson(const ProviderTool &tool);

// providerStatesJson は @tools の providers。
Json providerStatesJson(const std::vector<ProviderListing> &listings);

// findProviderTool は一覧から名前で探す。無ければ nullptr。
const ProviderTool *findProviderTool(const std::vector<ProviderListing> &listings,
                                     std::string_view name);

// callProviderTool は提供者のツールを引数 args で実行する。結果と失敗は ToolFn と同じ規約で
// 返す（失敗は status に書き込む）。引数の誤りは invalid_args。提供者が成否の出力で返した失敗は、
// その code・error・detail をそのまま返す。ルーチンが登録されていない・呼び出せない場合、
// 登録されたシグネチャが記述と一致しない（同じ名前が他にも登録されている場合を含む）場合、
// 出力の型が記述と異なる・成否の出力が規約に適合しない場合は internal で、detail の reason は
// provider_unavailable・provider_mismatch・provider_invalid_response。
Json callProviderTool(ProviderLink &link, const ProviderTool &tool, const Json &args,
                      ToolStatus &status);

}
