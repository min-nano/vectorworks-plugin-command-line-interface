#include "PluginPrefix.h"

#include "tools/Providers.h"
#include "tools/Text.h"

#include <cstddef>
#include <cstdint>
#include <iterator>
#include <optional>
#include <string>
#include <string_view>
#include <vector>

// 他のプラグイン（提供者）のルーチンの登録の読み取りと呼び出しの SDK の側。引数の検証・登録と
// 記述の照合・結果の解釈は src/core/Interop.cpp で、ここは core の値と SDK の引数テーブルの間で値を
// 写し替えるのみ（docs/plugin/interop.md「呼び出しの手順」）。根拠は SDK リファレンスの Findings
// 「Plug-in Interop」の「型ごとの受け渡し」・「名前と scope の決め方」・「登録されたシグネチャを
// 呼ぶ前に読む」（macOS の Vectorworks 2025・2026 と Windows の 2025 で同じ結果。Windows の 2026 は
// 測定していないが同じものとする）。

namespace VwCli::tools {

namespace {

using VectorWorks::Extension::GROUPID_ExtensionVSFunctions;
using VectorWorks::Extension::IExtensionVSFunctions;

// kSdkArgTypes は core::kArgTypes の各名前に対応する SDK の定数。core は SDK を含まないので値を
// 写して持ち、ここで一致を確かめる（写し間違えると、呼ばれた側が型の合わない値を読む）。
struct SdkArgType {
	std::string_view name;
	EPluginLibraryArgType code;
};

constexpr SdkArgType kSdkArgTypes[] = {
    {"kIntegerArgType", kIntegerArgType},
    {"kIntegerVarArgType", kIntegerVarArgType},
    {"kIntegerInOutArgType", kIntegerInOutArgType},
    {"kLongArgType", kLongArgType},
    {"kLongVarArgType", kLongVarArgType},
    {"kLongInOutArgType", kLongInOutArgType},
    {"kRealArgType", kRealArgType},
    {"kRealVarArgType", kRealVarArgType},
    {"kRealInOutArgType", kRealInOutArgType},
    {"kAngleArgType", kAngleArgType},
    {"kDistanceArgType", kDistanceArgType},
    {"kBooleanArgType", kBooleanArgType},
    {"kBooleanVarArgType", kBooleanVarArgType},
    {"kBooleanInOutArgType", kBooleanInOutArgType},
    {"kStringArgType", kStringArgType},
    {"kStringVarArgType", kStringVarArgType},
    {"kStringInOutArgType", kStringInOutArgType},
    {"kCharDynarrayArgType", kCharDynarrayArgType},
    {"kCharDynarrayVarArgType", kCharDynarrayVarArgType},
    {"kCharDynarrayInOutArgType", kCharDynarrayInOutArgType},
    {"kPointArgType", kPointArgType},
    {"kGlobalPointArgType", kGlobalPointArgType},
    {"kGlobalPointVarArgType", kGlobalPointVarArgType},
    {"kGlobalPointInOutArgType", kGlobalPointInOutArgType},
    {"kPointRecArgType", kPointRecArgType},
    {"kPointRecVarArgType", kPointRecVarArgType},
    {"k3DPointArgType", k3DPointArgType},
    {"k3DPointVarArgType", k3DPointVarArgType},
    {"kVectorArgType", kVectorArgType},
    {"kVectorVarArgType", kVectorVarArgType},
    {"kVectorInOutArgType", kVectorInOutArgType},
    {"kPoint3DRecArgType", kPoint3DRecArgType},
    {"kPoint3DRecVarArgType", kPoint3DRecVarArgType},
    {"kColorArgType", kColorArgType},
    {"kRGBColorRecArgType", kRGBColorRecArgType},
    {"kRGBColorRecVarArgType", kRGBColorRecVarArgType},
};

// sameAsSdk は core::kArgTypes の全ての型が kSdkArgTypes にあり、値が一致するか。
constexpr bool sameAsSdk() {
	if (std::size(kSdkArgTypes) != std::size(core::kArgTypes)) {
		return false;
	}
	for (const core::ArgType &type : core::kArgTypes) {
		bool matched = false;
		for (const SdkArgType &sdk : kSdkArgTypes) {
			if (sdk.name == type.name) {
				matched = static_cast<int>(sdk.code) == type.code;
				break;
			}
		}
		if (!matched) {
			return false;
		}
	}
	return true;
}

static_assert(sameAsSdk(), "core::kArgTypes differs from the SDK's EPluginLibraryArgType");
static_assert(core::kScopeUniversal == kVLIBScopeUniversal &&
                  core::kScopeVSOnly == kVLIBScopeVSOnly,
              "core's scopes differ from the SDK's");
static_assert(core::kMaxRoutineArgs == static_cast<std::size_t>(kMaxPluginLibraryArgs),
              "core::kMaxRoutineArgs differs from the SDK's kMaxPluginLibraryArgs");

// Released は GS_VWQueryInterface で得た実体を解放する。GS_VWQueryInterface は呼ぶたびに実体を
// 作成するので、読み終えたら必ず解放する（Findings「Plug-in Interop」の「登録されたシグネチャを
// 呼ぶ前に読む」）。
class Released {
public:
	explicit Released(IVWUnknown *unknown) : unknown_(unknown) {}
	Released(const Released &) = delete;
	Released &operator=(const Released &) = delete;
	~Released() { unknown_->Release(); }

private:
	IVWUnknown *unknown_;
};

// isVector は 3 次元の値を vecValue に置く型か（他の 3 次元の型は pt3Value）。
bool isVector(int code) {
	return code == kVectorArgType || code == kVectorVarArgType || code == kVectorInOutArgType;
}

// write は値を欄に書き込む。argType も書き込む（setter の無い型があるため、全ての型で argType と
// 共用体を直に書く。Findings「Plug-in Interop」の「型ごとの受け渡し」）。出力の欄も、値（0・空）を
// 書き込んでから渡す（Vectorworks も VWPluginLibraryArgTable も出力の欄を初期化しない。同）。
void write(PluginLibraryArg &slot, const core::ArgValue &value) {
	const int code = value.type->code;
	slot.argType = static_cast<EPluginLibraryArgType>(code);
	switch (value.type->shape) {
	case core::ArgShape::Integer16:
		slot.intValue = static_cast<short>(value.integer);
		break;
	case core::ArgShape::Integer32:
		slot.longValue = static_cast<Sint32>(value.integer);
		break;
	case core::ArgShape::Real:
		slot.realValue = value.real;
		break;
	case core::ArgShape::Boolean:
		slot.boolValue = value.boolean;
		break;
	case core::ArgShape::String:
		// UTF-8 は TXString(const char*) で渡す（同）。NUL を含む文字列は core が拒否している。
		slot.strValue = TXString(value.text.c_str());
		break;
	case core::ArgShape::Point2:
		slot.ptValue.x = value.x;
		slot.ptValue.y = value.y;
		break;
	case core::ArgShape::Point3:
		if (isVector(code)) {
			slot.vecValue.x = value.x;
			slot.vecValue.y = value.y;
			slot.vecValue.z = value.z;
		} else {
			slot.pt3Value.x = value.x;
			slot.pt3Value.y = value.y;
			slot.pt3Value.z = value.z;
		}
		break;
	case core::ArgShape::Rgb:
		slot.colorVar.redValue = value.red;
		slot.colorVar.greenValue = value.green;
		slot.colorVar.blueValue = value.blue;
		break;
	}
}

// read は欄の値を読む。argType が記述の型でなければ読まずに false を返す（VWFC の getter と同じく、
// 型の合わない欄を読むと黙って違う値になる。同）。
bool read(const PluginLibraryArg &slot, core::ArgValue &value) {
	const int code = value.type->code;
	if (static_cast<int>(slot.argType) != code) {
		return false;
	}
	switch (value.type->shape) {
	case core::ArgShape::Integer16:
		value.integer = slot.intValue;
		break;
	case core::ArgShape::Integer32:
		value.integer = slot.longValue;
		break;
	case core::ArgShape::Real:
		value.real = slot.realValue;
		break;
	case core::ArgShape::Boolean:
		// 真偽の欄には 0・1 以外の値も届く（同）。0 以外を真とする。
		value.boolean = slot.boolValue != 0;
		break;
	case core::ArgShape::String:
		value.text = utf8(slot.strValue);
		break;
	case core::ArgShape::Point2:
		value.x = slot.ptValue.x;
		value.y = slot.ptValue.y;
		break;
	case core::ArgShape::Point3: {
		const _WorldPt3 &point = isVector(code) ? slot.vecValue : slot.pt3Value;
		value.x = point.x;
		value.y = point.y;
		value.z = point.z;
		break;
	}
	case core::ArgShape::Rgb:
		value.red = slot.colorVar.redValue;
		value.green = slot.colorVar.greenValue;
		value.blue = slot.colorVar.blueValue;
		break;
	}
	return true;
}

// UndoLeftOpen は、生成の前に開いていなかった undo の記録が、破棄の際に開いていれば破棄する
// （EndAndRemoveUndoEvent）。docs/plugin/interop.md「決定事項」の undo。
// - 提供者が閉じ忘れると、利用者の次の取り消せる操作まで開いたままになり、その間の書き込みが
//   混在する。自身で開いていなくても閉じられる（Findings「Undo」）。
// - 残して閉じず（EndUndoEvent）に破棄するのは、閉じ忘れた記録は SDK の内部が開いた途中のもので
//   ありうるので、取り消すと図面が壊れうるため（Findings「Undo」）。提供者の変更は取り消せなくなる。
// - 開いているかは前面の図面ごとであるため、前面の図面が変わっていれば何もしない（他の図面の記録を
//   破棄しない）。前面の図面は図面の見出し（GetDrawingHeader）で照合し、図面が無ければ何もしない。
// - 提供者が例外を送出した場合も閉じるよう、破棄の際に行う。破棄の際の例外は送出しない。
class UndoLeftOpen {
public:
	UndoLeftOpen()
	    : header_(gSDK->GetDrawingHeader()),
	      wasOpen_(header_ == nullptr || gSDK->IsCurrentlyBuildingAnUndoEvent()) {}
	UndoLeftOpen(const UndoLeftOpen &) = delete;
	UndoLeftOpen &operator=(const UndoLeftOpen &) = delete;
	~UndoLeftOpen() {
		try {
			if (wasOpen_ || gSDK->GetDrawingHeader() != header_ ||
			    !gSDK->IsCurrentlyBuildingAnUndoEvent()) {
				return;
			}
			(void)gSDK->EndAndRemoveUndoEvent();
		} catch (...) {
			// 破棄の際に例外を送出しない（例外の経路で破棄されうるため）。
			return;
		}
	}

private:
	MCObjectHandle header_;
	bool wasOpen_;
};

class SdkProviderLink final : public core::ProviderLink {
public:
	// registered は全ての IExtensionVSFunctions を Vectorworks の並びの順に読み、名前が一致する
	// 関数を返す（CallPluginLibrary は並びで先のものを呼ぶ。IExtendedProps::GetExtensionByName は
	// IExtensionVSFunctions を返さない。同「登録されたシグネチャを呼ぶ前に読む」）。読み取れない
	// 拡張機能は飛ばす（測定では全てを読み取れた）。
	std::vector<core::RegisteredRoutine> registered(const std::string &routine) override {
		std::vector<core::RegisteredRoutine> found;
		const std::size_t count = ::GS_VWGetContainerInterfacesCount(GROUPID_ExtensionVSFunctions);
		for (std::size_t i = 0; i < count; ++i) {
			const VWIID iid = ::GS_VWGetContainerInterface(GROUPID_ExtensionVSFunctions, i);
			IVWUnknown *unknown = nullptr;
			if (::GS_VWQueryInterface(iid, &unknown) != kVCOMError_NoError || unknown == nullptr) {
				continue;
			}
			Released release(unknown);
			auto *functions = static_cast<IExtensionVSFunctions *>(unknown);
			const std::size_t functionCount = functions->GetFunctionsCount();
			for (std::size_t f = 0; f < functionCount; ++f) {
				if (!core::sameRoutineName(utf8(functions->GetFunctionName(f)), routine)) {
					continue;
				}
				core::RegisteredRoutine registration;
				registration.hasReturn = functions->GetFunctionHasReturnValue(f);
				registration.scope = functions->GetFunctionScope(f);
				const std::size_t params = functions->GetFunctionParamsCount(f);
				for (std::size_t p = 0; p < params; ++p) {
					registration.types.push_back(
					    static_cast<int>(functions->GetFunctionParamType(f, p)));
				}
				found.push_back(std::move(registration));
			}
		}
		return found;
	}

	// call は VWPluginLibraryArgTable（全ての欄の argType を kNullArgType
	// にする）に引数を書き込んで 呼ぶ（引数テーブルを自分で宣言すると、書き込まなかった欄の argType
	// が不定になる。Findings 「Plug-in Interop」の「【罠】生の PluginLibraryArgTable
	// を自分で宣言しない」）。第 3 引数は 0 （同「argType は setter が立てる」）。
	core::CallOutcome call(const std::string &routine, std::vector<core::ArgValue> &args,
	                       std::optional<core::ArgValue> &result) override {
		VWFC::PluginSupport::VWPluginLibraryArgTable table;
		PluginLibraryArgTable *raw = table;
		for (std::size_t i = 0; i < args.size(); ++i) {
			write(raw->args[i], args[i]);
		}
		const UndoLeftOpen undo;
		const bool called = gSDK->CallPluginLibrary(TXString(routine.c_str()), raw, 0);
		if (!called) {
			return core::CallOutcome::Absent;
		}
		// 全ての欄の型を確かめてから値を書き戻す（記述と異なる場合は、いずれの値も書き戻さない）。
		std::vector<core::ArgValue> written = args;
		for (std::size_t i = 0; i < written.size(); ++i) {
			if (written[i].type->direction != core::ArgDirection::In &&
			    !read(raw->args[i], written[i])) {
				return core::CallOutcome::WrongType;
			}
		}
		std::optional<core::ArgValue> returned = result;
		if (returned && !read(raw->functionResult, *returned)) {
			return core::CallOutcome::WrongType;
		}
		args = std::move(written);
		result = std::move(returned);
		return core::CallOutcome::Called;
	}
};

}

core::ProviderLink &providerLink() {
	static SdkProviderLink link;
	return link;
}

}
