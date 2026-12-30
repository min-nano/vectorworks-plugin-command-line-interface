#include "PluginPrefix.h"

#include "Interfaces/VectorWorks/Filing/IApplicationFolders.h"
#include "Interfaces/VectorWorks/Scripting/IPythonScriptEngine.h"

#include "core/Files.h"
#include "core/GeneralNotes.h"
#include "core/ScriptTools.h"
#include "tools/Script.h"
#include "tools/Text.h"

#include <cstdint>
#include <stdexcept>
#include <string>
#include <string_view>
#include <utility>
#include <vector>

// run_script の SDK の側。Python の実行・undo の記録・Error Output のパスを core::ScriptEngine
// として渡すのみで、包み・結果の解釈・Error Output の比較・前面を戻す手順は
// src/core/ScriptTools.cpp（docs/plugin/tools.md「run_script」。Findings「Script Execution」）。

namespace VwCli::tools {

namespace {

// Logger は ScriptContext_Begin に渡すロガー。出力と traceback は Begin に渡したロガーに届き、
// RunEx に渡したロガーには届かない（Findings「Script Execution」の「ロガーと出力」）。print 1 回は
// 本文と改行の 2 回の呼び出しに分かれて届くため、連結して保持する。
class Logger final : public VectorWorks::Scripting::IPythonLogger {
public:
	void LogStdOut(const char *msg) override {
		if (msg != nullptr) {
			out += msg;
		}
	}
	void LogStdErr(const char *msg) override {
		if (msg != nullptr) {
			err += msg;
		}
	}

	std::string out;
	std::string err;
};

class SdkScriptEngine final : public core::ScriptEngine {
public:
	core::EngineRun run(const std::string &source) override {
		VectorWorks::Scripting::IPythonScriptEnginePtr engine(
		    VectorWorks::Scripting::IID_PythonScriptEngine);
		if (!engine) {
			throw std::runtime_error(
			    "Python のエンジン（IPythonScriptEngine）を取得できませんでした");
		}
		// RunEx にも同じロガーを渡す（Findings の通り届かないが、届いた場合も失わないように）。
		// スクリプトが開始したスレッドが実行の後に出力する場合は扱わない（docs/plugin/tools.md
		// 「制約」。ロガーの寿命は SDK リファレンスで未確認）。
		Logger logger;
		core::EngineRun result;
		result.begin =
		    static_cast<std::uint32_t>(engine->ScriptContext_Begin(TXString(source), &logger));
		if (result.begin == kVCOMError_NoError) {
			result.run = static_cast<std::uint32_t>(engine->ScriptContext_RunEx(&logger));
		}
		result.out = std::move(logger.out);
		result.err = std::move(logger.err);
		return result;
	}

	// SetUndoMethod(kUndoSwapObjects) と NameUndoEvent が記録の開始を兼ねる（Findings「Undo」）。
	// スクリプトの作成したものは、この記録の中で取り消し 1 回で戻る（Findings「Script Execution」の
	// 「undo」）。
	void beginUndo(std::string_view name) override {
		gSDK->SetUndoMethod(kUndoSwapObjects);
		gSDK->NameUndoEvent(TXString(std::string(name)));
	}

	// スクリプトが取り消しを実行すると記録は既に閉じている（Findings「Undo」の「取り消しを実行すると、
	// 開きかけのイベントごと終わる」）ため、開いている場合のみ閉じる。
	void endUndo() override {
		if (gSDK->IsCurrentlyBuildingAnUndoEvent()) {
			(void)gSDK->EndUndoEvent();
		}
	}

	// ユーザーフォルダ（GetUserFolder）の直下。名前は OS で異なる（Findings「Script Execution」の
	// 「Windows」）。
	std::string errorOutputPath() override {
		VectorWorks::Filing::IApplicationFoldersPtr folders(
		    VectorWorks::Filing::IID_ApplicationFolders);
		VectorWorks::Filing::IFolderIdentifierPtr folder;
		TXString full;
		if (!folders || folders->GetUserFolder(&folder) != kVCOMError_NoError || !folder ||
		    folder->GetFullPath(full) != kVCOMError_NoError) {
			return {};
		}
#if GS_WIN
		constexpr std::string_view kName = core::kErrorOutputWindows;
#else
		constexpr std::string_view kName = core::kErrorOutputMac;
#endif
		return core::files::join(utf8(full), kName);
	}
};

// referencedLayers は前面の図面の、参照で取り込まれたレイヤの名前（判定は layers と同じ。
// Findings「Layers and Stories」の「参照で入ってきたレイヤ」）。
std::vector<std::string> referencedLayers() {
	std::vector<std::string> names;
	for (MCObjectHandle layer = gSDK->FirstMemberObj(gSDK->GetDrawingHeader()); layer != nullptr;
	     layer = gSDK->NextObject(layer)) {
		if (gSDK->GetObjectTypeN(layer) == ::kLayerNode &&
		    gSDK->IsObjectFromReferencedFile(layer) != 0) {
			TXString name;
			gSDK->GetObjectName(layer, name);
			names.push_back(utf8(name));
		}
	}
	return names;
}

}

core::Json runScriptIn(const core::Json &args, core::Documents &docs, core::ToolStatus &status) {
	SdkScriptEngine engine;
	return core::runScript(args, docs, engine, status);
}

core::Json generalNotesIn(const core::Json &args, core::Documents &docs, core::ToolStatus &status) {
	SdkScriptEngine engine;
	return core::generalNotes(args, docs, engine, status);
}

core::Json setGeneralNotesIn(const core::Json &args, core::Documents &docs,
                             core::ToolStatus &status) {
	SdkScriptEngine engine;
	return core::setGeneralNotes(args, docs, engine, referencedLayers, status);
}

}
