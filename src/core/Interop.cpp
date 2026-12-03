#include "core/Interop.h"

#include "core/Files.h"
#include "core/Protocol.h"

#include <algorithm>
#include <clocale>
#include <cmath>
#include <cstdlib>
#include <exception>
#include <map>
#include <set>
#include <utility>

namespace VwCli::core {

namespace {

using enum ArgShape;
using enum ArgDirection;

// kArgTypes は cli-tools.json に記述できる SDK の定数名と値（MiniCadCallBacks.h の
// EPluginLibraryArgType）。ハンドル・ポインタ・関数参照・様式は JSON から安全に作れないので
// 記述できない。kColorVarArgType は値の置き場所が SDK の中で定まらない（intValue か colorVar
// か）ので 記述できない（docs/plugin/interop.md「型」。Findings「Plug-in
// Interop」「型ごとの受け渡し」）。
constexpr ArgType kArgTypes[] = {
    {"kIntegerArgType", 1, Integer16, In},
    {"kIntegerVarArgType", 2, Integer16, Out},
    {"kIntegerInOutArgType", 40, Integer16, InOut},
    {"kLongArgType", 3, Integer32, In},
    {"kLongVarArgType", 4, Integer32, Out},
    {"kLongInOutArgType", 41, Integer32, InOut},
    {"kRealArgType", 5, Real, In},
    {"kRealVarArgType", 6, Real, Out},
    {"kRealInOutArgType", 43, Real, InOut},
    {"kAngleArgType", 7, Real, In},
    {"kDistanceArgType", 8, Real, In},
    {"kBooleanArgType", 16, Boolean, In},
    {"kBooleanVarArgType", 17, Boolean, Out},
    {"kBooleanInOutArgType", 42, Boolean, InOut},
    {"kStringArgType", 18, String, In},
    {"kStringVarArgType", 19, String, Out},
    {"kStringInOutArgType", 45, String, InOut},
    {"kCharDynarrayArgType", 22, String, In},
    {"kCharDynarrayVarArgType", 23, String, Out},
    {"kCharDynarrayInOutArgType", 46, String, InOut},
    {"kPointArgType", 9, Point2, In},
    {"kGlobalPointArgType", 10, Point2, In},
    {"kGlobalPointVarArgType", 11, Point2, Out},
    {"kGlobalPointInOutArgType", 47, Point2, InOut},
    {"kPointRecArgType", 30, Point2, In},
    {"kPointRecVarArgType", 31, Point2, Out},
    {"k3DPointArgType", 12, Point3, In},
    {"k3DPointVarArgType", 13, Point3, Out},
    {"kVectorArgType", 14, Point3, In},
    {"kVectorVarArgType", 15, Point3, Out},
    {"kVectorInOutArgType", 48, Point3, InOut},
    {"kPoint3DRecArgType", 32, Point3, In},
    {"kPoint3DRecVarArgType", 33, Point3, Out},
    {"kColorArgType", 27, Integer16, In},
    {"kRGBColorRecArgType", 34, Rgb, In},
    {"kRGBColorRecVarArgType", 35, Rgb, Out},
};

// 記述の形式の版（cli-tools.json の format）。
constexpr std::int64_t kToolsFormat = 1;

constexpr std::string_view kRoleStatus = "status";

bool segmentChar(char c) {
	return (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-';
}

bool asciiLetter(char c) { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z'); }

bool asciiAlnum(char c) { return asciiLetter(c) || (c >= '0' && c <= '9'); }

char asciiLower(char c) { return c >= 'A' && c <= 'Z' ? static_cast<char>(c - 'A' + 'a') : c; }

// routineKey は大文字と小文字を区別しない照合の鍵。
std::string routineKey(std::string_view name) {
	std::string key(name);
	std::ranges::transform(key, key.begin(), asciiLower);
	return key;
}

std::optional<ToolKind> kindOf(const std::string &name) {
	if (name == protocol::kKindRead) {
		return ToolKind::Read;
	}
	if (name == protocol::kKindWrite) {
		return ToolKind::Write;
	}
	if (name == protocol::kKindApp) {
		return ToolKind::App;
	}
	return std::nullopt;
}

// shapeSchema は型の JSON Schema。
Json shapeSchema(ArgShape shape) {
	auto number = [] { return Json::object({{"type", Json::string("number")}}); };
	auto point = [&](bool withZ) {
		Json properties = Json::object({{"x", number()}, {"y", number()}});
		Json required = Json::array({Json::string("x"), Json::string("y")});
		if (withZ) {
			properties.set("z", number());
			required.push(Json::string("z"));
		}
		return Json::object({{"type", Json::string("object")},
		                     {"properties", std::move(properties)},
		                     {"required", std::move(required)},
		                     {"additionalProperties", Json::boolean(false)}});
	};
	auto integer = [](std::int64_t min, std::int64_t max) {
		return Json::object({{"type", Json::string("integer")},
		                     {"minimum", Json::integer(min)},
		                     {"maximum", Json::integer(max)}});
	};
	switch (shape) {
	case Integer16:
		return integer(-32768, 32767);
	case Integer32:
		return integer(-2147483648LL, 2147483647);
	case Real:
		return number();
	case Boolean:
		return Json::object({{"type", Json::string("boolean")}});
	case String:
		return Json::object({{"type", Json::string("string")}});
	case Point2:
		return point(false);
	case Rgb: {
		auto component = [&] { return integer(-2147483648LL, 2147483647); };
		return Json::object(
		    {{"type", Json::string("object")},
			 {"properties",
			  Json::object({{"red", component()}, {"green", component()}, {"blue", component()}})},
			 {"required",
			  Json::array({Json::string("red"), Json::string("green"), Json::string("blue")})},
			 {"additionalProperties", Json::boolean(false)}});
	}
	case Point3:
		break;
	}
	return point(true);
}

// readNumber は JSON の数を有限の実数にする。有限でなければ（桁溢れ）空。0 に近すぎる値は 0 か
// 非正規化数になる（値として受け付ける）。
//
// std::from_chars は実数を読めない標準ライブラリがある（mac のビルドの Xcode 16.2 の libc++）ので
// std::strtod で読む。strtod は小数点の文字をロケールから取るので（Vectorworks がロケールを
// 設定しうる）、JSON の . を現在のロケールの小数点に置き換えてから読む。
std::optional<double> readNumber(const Json &value) {
	std::string text = value.numberText();
	if (std::size_t dot = text.find('.'); dot != std::string::npos) {
		const char *point = std::localeconv()->decimal_point;
		text.replace(dot, 1, point && *point ? point : ".");
	}
	char *end = nullptr;
	double number = std::strtod(text.c_str(), &end);
	if (end != text.c_str() + text.size() || !std::isfinite(number)) {
		return std::nullopt;
	}
	return number;
}

// readValue は JSON の値を型 type の値にする。読めなければ空で、why に理由を書き込む。
std::optional<ArgValue> readValue(const ArgType &type, const Json &value, std::string &why) {
	ArgValue arg;
	arg.type = &type;
	auto integerOf = [&](const Json &number, std::int64_t min, std::int64_t max,
	                     std::int64_t &out) -> bool {
		if (!number.isNumber()) {
			why = "整数ではありません";
			return false;
		}
		IntegerValue read = number.signedIntegerValue();
		if (read.check != IntegerCheck::Integer || read.value < min || read.value > max) {
			why = "範囲内の整数（" + std::to_string(min) + "〜" + std::to_string(max) +
			      "）ではありません";
			return false;
		}
		out = read.value;
		return true;
	};
	auto integer = [&](std::int64_t min, std::int64_t max) -> bool {
		return integerOf(value, min, max, arg.integer);
	};
	auto rgb = [&]() -> bool {
		if (!value.isObject()) {
			why = "オブジェクトではありません";
			return false;
		}
		for (const Json::Member &member : value.members()) {
			if (member.first != "red" && member.first != "green" && member.first != "blue") {
				why = "知らないキーがあります: " + member.first;
				return false;
			}
		}
		for (auto [key, out] : {std::pair{"red", &arg.red}, std::pair{"green", &arg.green},
		                        std::pair{"blue", &arg.blue}}) {
			const Json *member = value.find(key);
			std::int64_t read = 0;
			if (!member) {
				why = std::string(key) + " がありません";
				return false;
			}
			if (!integerOf(*member, -2147483648LL, 2147483647, read)) {
				why = std::string(key) + " が" + why;
				return false;
			}
			*out = static_cast<std::int32_t>(read);
		}
		return true;
	};
	auto coordinate = [&](std::string_view key, double &out) -> bool {
		const Json *member = value.find(key);
		std::optional<double> number;
		if (member && member->isNumber()) {
			number = readNumber(*member);
		}
		if (!number) {
			why = std::string(key) + " が有限の数ではありません";
			return false;
		}
		out = *number;
		return true;
	};
	auto point = [&](bool withZ) -> bool {
		if (!value.isObject()) {
			why = "オブジェクトではありません";
			return false;
		}
		for (const Json::Member &member : value.members()) {
			if (member.first != "x" && member.first != "y" && (!withZ || member.first != "z")) {
				why = "知らないキーがあります: " + member.first;
				return false;
			}
		}
		return coordinate("x", arg.x) && coordinate("y", arg.y) &&
		       (!withZ || coordinate("z", arg.z));
	};
	bool ok = false;
	switch (type.shape) {
	case Integer16:
		ok = integer(-32768, 32767);
		break;
	case Integer32:
		ok = integer(-2147483648LL, 2147483647);
		break;
	case Real:
		if (value.isNumber()) {
			std::optional<double> number = readNumber(value);
			if (number) {
				arg.real = *number;
				ok = true;
			}
		}
		if (!ok) {
			why = "有限の数ではありません";
		}
		break;
	case Boolean:
		ok = value.isBool();
		if (ok) {
			arg.boolean = value.asBool();
		} else {
			why = "真偽ではありません";
		}
		break;
	case String:
		ok = value.isString() && value.asString().find('\0') == std::string::npos;
		if (ok) {
			arg.text = value.asString();
		} else {
			why = value.isString() ? "NUL を含みます" : "文字列ではありません";
		}
		break;
	case Point2:
		ok = point(false);
		break;
	case Point3:
		ok = point(true);
		break;
	case Rgb:
		ok = rgb();
		break;
	}
	if (!ok) {
		return std::nullopt;
	}
	return arg;
}

// valueJson は値を結果の JSON にする。
Json valueJson(const ArgValue &value) {
	auto point = [&](bool withZ) {
		Json out = Json::object({{"x", Json::real(value.x)}, {"y", Json::real(value.y)}});
		if (withZ) {
			out.set("z", Json::real(value.z));
		}
		return out;
	};
	switch (value.type->shape) {
	case Integer16:
	case Integer32:
		return Json::integer(value.integer);
	case Real:
		return Json::real(value.real);
	case Boolean:
		return Json::boolean(value.boolean);
	case String:
		return Json::string(value.text);
	case Point2:
		return point(false);
	case Rgb:
		return Json::object({{"red", Json::integer(value.red)},
		                     {"green", Json::integer(value.green)},
		                     {"blue", Json::integer(value.blue)}});
	case Point3:
		break;
	}
	return point(true);
}

// ToolDraft は記述の 1 行を読んだもの。error が空でなければ掲載しない。
struct ToolDraft {
	ProviderTool tool;
	std::string error;
};

// readParam は記述の引数 1 つを読む。誤りがあれば理由を返す。
std::optional<std::string> readParam(const Json &entry, ProviderParam &param) {
	if (!entry.isObject()) {
		return "params の要素がオブジェクトではありません";
	}
	const Json *name = entry.find("name");
	if (!name || !name->isString() || name->asString().empty()) {
		return "params に name が空でない文字列でない引数があります";
	}
	param.name = name->asString();
	const Json *type = entry.find("type");
	param.type = type && type->isString() ? findArgType(type->asString()) : nullptr;
	if (!param.type) {
		return "引数 " + param.name + " の type が記述できる型ではありません";
	}
	if (const Json *role = entry.find("role")) {
		if (!role->isString() || role->asString() != kRoleStatus) {
			return "引数 " + param.name + " の role が status ではありません";
		}
		if (param.type->direction != Out || param.type->shape != String) {
			return "成否を返す引数 " + param.name + " は文字列の出力（…VarArgType）にします";
		}
		param.status = true;
	}
	if (const Json *fallback = entry.find("default")) {
		if (param.type->direction == Out) {
			return "出力の引数 " + param.name + " に default は書けません";
		}
		std::string why;
		if (!readValue(*param.type, *fallback, why)) {
			return "引数 " + param.name + " の default が誤っています: " + why;
		}
		param.fallback = *fallback;
	}
	return std::nullopt;
}

// readTool は記述のツール 1 つを読む。
ToolDraft readTool(const std::string &provider, const Json &entry) {
	ToolDraft draft;
	ProviderTool &tool = draft.tool;
	const Json *name = entry.isObject() ? entry.find("name") : nullptr;
	if (!name || !name->isString() || !validToolName(name->asString())) {
		draft.error = "name が綴り [a-z0-9_-]+(\\.[a-z0-9_-]+)* を満たしません";
		return draft;
	}
	tool.name = provider + "." + name->asString();
	const Json *description = entry.find("description");
	if (!description || !description->isString()) {
		draft.error = "description が文字列ではありません";
		return draft;
	}
	tool.description = description->asString();
	// kind を示さないツールは write とする（図面を変更するかを判別できないため。
	// docs/design.md「他のプラグインのツール」）。未知の種類は既定値に読み替えない。
	if (const Json *kind = entry.find("kind")) {
		std::optional<ToolKind> known = kind->isString() ? kindOf(kind->asString()) : std::nullopt;
		if (!known) {
			draft.error = "kind が read・write・app のいずれでもありません";
			return draft;
		}
		tool.kind = *known;
	}
	const Json *routine = entry.find("routine");
	if (!routine || !routine->isString() || !validRoutineName(routine->asString())) {
		draft.error =
		    "routine が綴り <接頭辞>_<名前>（[A-Za-z][A-Za-z0-9]*_[A-Za-z0-9_]+）を満たしません";
		return draft;
	}
	tool.routine = routine->asString();
	const Json *params = entry.find("params");
	if (params && !params->isArray()) {
		draft.error = "params が配列ではありません";
		return draft;
	}
	if (params && params->items().size() > kMaxRoutineArgs) {
		draft.error = "引数が " + std::to_string(kMaxRoutineArgs) + " を超えます";
		return draft;
	}
	Json properties = Json::object();
	Json required = Json::array();
	std::set<std::string> names;
	int statuses = 0;
	const Json::Array none;
	for (const Json &item : params ? params->items() : none) {
		ProviderParam param;
		if (std::optional<std::string> error = readParam(item, param)) {
			draft.error = *error;
			return draft;
		}
		if (!names.insert(param.name).second) {
			draft.error = "同じ名前の引数が 2 つあります: " + param.name;
			return draft;
		}
		statuses += param.status ? 1 : 0;
		if (param.type->direction != Out) {
			Json schema = shapeSchema(param.type->shape);
			if (const Json *about = item.find("description"); about && about->isString()) {
				schema.set("description", *about);
			}
			if (param.fallback) {
				schema.set("default", *param.fallback);
			} else {
				required.push(Json::string(param.name));
			}
			properties.set(param.name, std::move(schema));
		}
		tool.params.push_back(std::move(param));
	}
	if (const Json *result = entry.find("return")) {
		const Json *type = result->isObject() ? result->find("type") : nullptr;
		tool.returnType = type && type->isString() ? findArgType(type->asString()) : nullptr;
		if (!tool.returnType || tool.returnType->direction != In) {
			draft.error = "return の type が記述できる型（Var・InOut でないもの）ではありません";
			return draft;
		}
		if (const Json *role = result->find("role")) {
			if (!role->isString() || role->asString() != kRoleStatus ||
			    tool.returnType->shape != String) {
				draft.error = "成否を返す戻り値は、role を status とした文字列にします";
				return draft;
			}
			tool.returnIsStatus = true;
			++statuses;
		}
	}
	if (statuses > 1) {
		draft.error = "成否を返すもの（role が status）が 2 つ以上あります";
		return draft;
	}
	Json schema = Json::object({{"type", Json::string("object")},
	                            {"properties", std::move(properties)},
	                            {"additionalProperties", Json::boolean(false)}});
	if (!required.items().empty()) {
		schema.set("required", std::move(required));
	}
	tool.inputSchema = std::move(schema);
	return draft;
}

// readListing は 1 つの提供者の記述を読む。ルーチンの重複は listProviders が後で確かめる。
ProviderListing readListing(const ProviderSource &source, std::vector<ToolDraft> &drafts) {
	ProviderListing listing;
	listing.name = source.name;
	auto invalid = [&](std::string error) {
		listing.state = ProviderState::Invalid;
		listing.error = std::move(error);
		return listing;
	};
	if (!source.text) {
		return invalid(source.error.empty() ? std::string(kToolsFile) + " を読めません"
		                                    : source.error);
	}
	std::string error;
	std::optional<Json> json = Json::parse(*source.text, protocol::kMaxNestingDepth, &error);
	if (!json) {
		return invalid(std::string(kToolsFile) + " を JSON として読めません（" + error + "）");
	}
	const Json *format = json->isObject() ? json->find("format") : nullptr;
	if (!format || !format->isNumber() || format->asInt64() != kToolsFormat) {
		return invalid(std::string(kToolsFile) + " の format が " + std::to_string(kToolsFormat) +
		               " ではありません");
	}
	const Json *tools = json->find("tools");
	if (!tools || !tools->isArray()) {
		return invalid(std::string(kToolsFile) + " の tools が配列ではありません");
	}
	std::set<std::string> seen;
	for (const Json &entry : tools->items()) {
		ToolDraft draft = readTool(source.name, entry);
		if (draft.error.empty() && !seen.insert(draft.tool.name).second) {
			draft.error = "同じ名前のツールが 2 つあります";
		}
		drafts.push_back(std::move(draft));
	}
	return listing;
}

// registrationMismatch は登録されたルーチン（名前が一致するもの全て）が記述と一致しない理由を返す。
// 一致すれば空。VW は引数の表の型を照合しないので（Findings「Plug-in
// Interop」「型ごとの受け渡し」）、
// 記述と登録が異なるまま呼ぶと、呼ばれた側が型の合わない値を読む。
std::optional<std::string> registrationMismatch(const ProviderTool &tool,
                                                const std::vector<RegisteredRoutine> &found) {
	if (found.size() > 1) {
		// CallPluginLibrary は先に登録されたものを呼び、それが提供者のものかを判別できない。
		return "ルーチン " + tool.routine + " が " + std::to_string(found.size()) +
		       " 個登録されています";
	}
	const RegisteredRoutine &routine = found.front();
	std::vector<int> expected;
	for (const ProviderParam &param : tool.params) {
		expected.push_back(param.type->code);
	}
	if (tool.returnType) {
		expected.push_back(tool.returnType->code);
	}
	if (routine.hasReturn != (tool.returnType != nullptr) || routine.types != expected) {
		return "ルーチン " + tool.routine + " の登録されたシグネチャが " + std::string(kToolsFile) +
		       " の記述と異なります";
	}
	return std::nullopt;
}

}

const ArgType *findArgType(std::string_view name) {
	auto found = std::ranges::find(kArgTypes, name, &ArgType::name);
	return found == std::end(kArgTypes) ? nullptr : &*found;
}

std::span<const ArgType> argTypes() { return kArgTypes; }

bool sameRoutineName(std::string_view a, std::string_view b) {
	return std::ranges::equal(a, b, {}, asciiLower, asciiLower);
}

bool validRoutineName(std::string_view name) {
	std::size_t separator = name.find('_');
	if (separator == std::string_view::npos || separator == 0 || separator + 1 == name.size() ||
	    !asciiLetter(name.front())) {
		return false;
	}
	return std::all_of(name.begin(), name.begin() + static_cast<std::ptrdiff_t>(separator),
	                   asciiAlnum) &&
	       std::all_of(name.begin() + static_cast<std::ptrdiff_t>(separator) + 1, name.end(),
	                   [](char c) { return asciiAlnum(c) || c == '_'; });
}

std::vector<ProviderSource> DirectoryCatalog::load() {
	std::vector<ProviderSource> sources;
	std::optional<std::vector<std::string>> names = files::list(pluginsDir_);
	if (!names) {
		return sources;
	}
	std::ranges::sort(*names);
	for (const std::string &name : *names) {
		if (!validProviderName(name)) {
			continue;
		}
		std::string folder = files::join(pluginsDir_, name);
		// 存在の確認は開いて読むことで行う（files::read は待機せず、通常のファイルのみを開く）。
		bool installed = std::ranges::any_of(kInstallRecords, [&](std::string_view record) {
			return files::read(files::join(folder, record), 1).has_value();
		});
		std::optional<std::string> text =
		    installed ? files::read(files::join(folder, kToolsFile), kMaxToolsFileBytes + 1)
			          : std::nullopt;
		if (!text) {
			continue;
		}
		ProviderSource source{name, std::move(text), ""};
		if (source.text && source.text->size() > kMaxToolsFileBytes) {
			source.text.reset();
			source.error = std::string(kToolsFile) + " が大きすぎます";
		}
		sources.push_back(std::move(source));
	}
	return sources;
}

std::optional<std::string> pluginsDirOf(const std::string &spoolDir) {
	// <Plug-Ins>/cli/spool から 2 段遡る。
	std::string path = spoolDir;
	for (int i = 0; i < 2; ++i) {
		auto end = std::find_if(path.rbegin(), path.rend(), files::isSeparator);
		if (end == path.rend()) {
			return std::nullopt;
		}
		path.erase(static_cast<std::size_t>(path.rend() - end) - 1);
	}
	if (path.empty()) {
		return std::nullopt;
	}
	return path;
}

bool validProviderName(std::string_view name) {
	return !name.empty() && std::ranges::all_of(name, segmentChar);
}

bool validToolName(std::string_view name) {
	bool segmentStart = true;
	for (char c : name) {
		if (c == '.') {
			if (segmentStart) {
				return false;
			}
			segmentStart = true;
		} else if (segmentChar(c)) {
			segmentStart = false;
		} else {
			return false;
		}
	}
	return !segmentStart;
}

std::string_view providerStateName(ProviderState state) {
	switch (state) {
	case ProviderState::Listed:
		return "listed";
	case ProviderState::Invalid:
		break;
	}
	return "invalid";
}

std::vector<ProviderListing> listProviders(ProviderCatalog &catalog) {
	std::vector<ProviderListing> listings;
	std::vector<std::vector<ToolDraft>> drafts;
	for (const ProviderSource &source : catalog.load()) {
		drafts.emplace_back();
		listings.push_back(readListing(source, drafts.back()));
	}
	// 同じルーチンを記述したツールが 2 つ以上あれば、いずれも掲載しない。CallPluginLibrary は名前
	// のみで呼ぶので、どちらの記述が登録と一致するかを判別できない。名前は Vectorworks と同じく
	// 大文字と小文字を区別せずに照合する。
	std::map<std::string, int> routines;
	for (const auto &list : drafts) {
		for (const ToolDraft &draft : list) {
			if (draft.error.empty()) {
				++routines[routineKey(draft.tool.routine)];
			}
		}
	}
	for (std::size_t i = 0; i < listings.size(); ++i) {
		for (ToolDraft &draft : drafts[i]) {
			if (draft.error.empty() && routines[routineKey(draft.tool.routine)] > 1) {
				draft.error =
				    "ルーチン " + draft.tool.routine + " を記述したツールが他にもあります";
			}
			if (draft.error.empty()) {
				listings[i].tools.push_back(std::move(draft.tool));
			} else {
				listings[i].skipped.push_back(
				    SkippedTool{draft.tool.name.empty() ? "?" : draft.tool.name, draft.error});
			}
		}
	}
	return listings;
}

Json providerToolJson(const ProviderTool &tool) {
	return Json::object({{"name", Json::string(tool.name)},
	                     {"description", Json::string(tool.description)},
	                     {"inputSchema", tool.inputSchema},
	                     {"kind", Json::string(std::string(kindName(tool.kind)))}});
}

Json providerStatesJson(const std::vector<ProviderListing> &listings) {
	Json states = Json::array();
	for (const ProviderListing &listing : listings) {
		Json state =
		    Json::object({{"name", Json::string(listing.name)},
			              {"state", Json::string(std::string(providerStateName(listing.state)))}});
		if (listing.state == ProviderState::Invalid) {
			state.set("error", Json::string(listing.error));
		}
		if (!listing.skipped.empty()) {
			Json skipped = Json::array();
			for (const SkippedTool &tool : listing.skipped) {
				skipped.push(Json::object(
				    {{"name", Json::string(tool.name)}, {"error", Json::string(tool.error)}}));
			}
			state.set("skipped", std::move(skipped));
		}
		states.push(std::move(state));
	}
	return states;
}

const ProviderTool *findProviderTool(const std::vector<ProviderListing> &listings,
                                     std::string_view name) {
	for (const ProviderListing &listing : listings) {
		auto found = std::ranges::find(listing.tools, name, &ProviderTool::name);
		if (found != listing.tools.end()) {
			return &*found;
		}
	}
	return nullptr;
}

Json callProviderTool(ProviderLink &link, const ProviderTool &tool, const Json &args,
                      ToolStatus &status) {
	auto invalidArgs = [&](const std::string &why) {
		status.code = ErrorCode::InvalidArgs;
		status.message = tool.name + " の引数が誤っています: " + why;
		return Json();
	};
	auto internal = [&](std::string message, std::string_view reason) {
		status.code = ErrorCode::Internal;
		status.message = std::move(message);
		status.detail = Json::object({{"reason", Json::string(std::string(reason))}});
		return Json();
	};
	// 未知の引数は誤りとする（通信規則「互換性」。綴りの誤りを黙って無視しない）。
	for (const Json::Member &member : args.members()) {
		auto known = std::ranges::find_if(tool.params, [&](const ProviderParam &param) {
			return param.name == member.first && param.type->direction != Out;
		});
		if (known == tool.params.end()) {
			return invalidArgs("知らない引数です: " + member.first);
		}
	}
	std::vector<ArgValue> values;
	for (const ProviderParam &param : tool.params) {
		if (param.type->direction == Out) {
			ArgValue out;
			out.type = param.type;
			values.push_back(std::move(out));
			continue;
		}
		const Json *given = args.find(param.name);
		const Json *value = given ? given : (param.fallback ? &*param.fallback : nullptr);
		if (!value) {
			return invalidArgs(param.name + " がありません");
		}
		std::string why;
		std::optional<ArgValue> read = readValue(*param.type, *value, why);
		if (!read) {
			return invalidArgs(param.name + " が" + why);
		}
		values.push_back(std::move(*read));
	}
	std::optional<ArgValue> result;
	if (tool.returnType) {
		result.emplace();
		result->type = tool.returnType;
	}
	std::vector<RegisteredRoutine> found = link.registered(tool.routine);
	if (found.empty()) {
		return internal("ルーチン " + tool.routine + " が登録されていません（" + tool.name +
		                    " の提供者が読み込まれていません）",
		                "provider_unavailable");
	}
	if (std::optional<std::string> mismatch = registrationMismatch(tool, found)) {
		return internal(*mismatch, "provider_mismatch");
	}
	switch (link.call(tool.routine, values, result)) {
	case CallOutcome::Called:
		break;
	case CallOutcome::Absent:
		return internal("ルーチン " + tool.routine + " を呼び出せませんでした（" + tool.name +
		                    " の提供者が読み込まれていません）",
		                "provider_unavailable");
	case CallOutcome::WrongType:
		return internal("ルーチン " + tool.routine + " の出力の型が " + std::string(kToolsFile) +
		                    " の記述と異なります",
		                "provider_invalid_response");
	}

	// 成否を返す出力があれば、それを応答として読む（docs/plugin/interop.md「成否」）。
	const std::string *statusText = nullptr;
	if (tool.returnIsStatus && result) {
		statusText = &result->text;
	}
	for (std::size_t i = 0; i < tool.params.size(); ++i) {
		if (tool.params[i].status) {
			statusText = &values[i].text;
		}
	}
	if (statusText) {
		std::string error;
		std::optional<Json> envelope = Json::parse(*statusText, protocol::kMaxNestingDepth, &error);
		const Json &reply = envelope ? *envelope : Json();
		const Json *ok = reply.find("ok");
		if (!ok || !ok->isBool()) {
			return internal(tool.name + " の成否の出力が {\"ok\":…} ではありません",
			                "provider_invalid_response");
		}
		if (!ok->asBool()) {
			const Json *code = reply.find("code");
			const Json *message = reply.find("error");
			const Json *detail = reply.find("detail");
			bool knownCode = code && code->isString() &&
			                 (code->asString() == protocol::kCodeInvalidArgs ||
			                  code->asString() == protocol::kCodeInternal);
			if (!knownCode || !message || !message->isString() || (detail && !detail->isObject())) {
				return internal(tool.name + " の成否の出力の失敗が規約に適合しません",
				                "provider_invalid_response");
			}
			status.code = code->asString() == protocol::kCodeInvalidArgs ? ErrorCode::InvalidArgs
			                                                             : ErrorCode::Internal;
			status.message = message->asString();
			if (detail) {
				status.detail = *detail;
			}
			return Json();
		}
	}

	Json out = Json::object();
	for (std::size_t i = 0; i < tool.params.size(); ++i) {
		const ProviderParam &param = tool.params[i];
		if (param.type->direction != In && !param.status) {
			out.set(param.name, valueJson(values[i]));
		}
	}
	Json reply = Json::object();
	if (result && !tool.returnIsStatus) {
		reply.set("return", valueJson(*result));
	}
	if (!out.members().empty()) {
		reply.set("out", std::move(out));
	}
	return reply;
}

}
