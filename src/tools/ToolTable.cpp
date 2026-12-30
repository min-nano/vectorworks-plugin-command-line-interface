#include "tools/ToolTable.h"

#include "tools/Tools.h"

#include "core/DocumentTools.h"
#include "core/GeneralNotes.h"
#include "core/Ping.h"
#include "core/Quit.h"
#include "core/ReadTools.h"
#include "core/ScriptTools.h"

namespace VwCli::tools {

namespace {

// 名前・説明・inputSchema・種類は src/core の各ツールの定数（ToolSpec。constexpr であるため
// 一覧も定数で初期化され、静的な初期化の順序に依存しない）を使用し、種類を無 SDK のテストで
// 検証する（open・activate・save・close・export_pdf・quit は App、run_script・set_general_notes は
// Write。 Read
// として登録すると占有なしで保存・閉じる・書き出す・終了を依頼する・図面を変更できる）。
constexpr core::Tool kTools[] = {
    core::toolOf(core::kPingSpec, &ping),
    core::toolOf(core::kLayersSpec, &layers),
    core::toolOf(core::kClassesSpec, &classes),
    core::toolOf(core::kLayerObjectsSpec, &layerObjects),
    core::toolOf(core::kObjectCountsSpec, &objectCounts),
    core::toolOf(core::kGeneralNotesSpec, &generalNotes),
    core::toolOf(core::kDocumentsSpec, &documents),
    core::toolOf(core::kOpenSpec, &openDocument),
    core::toolOf(core::kActivateSpec, &activate),
    core::toolOf(core::kSaveSpec, &save),
    core::toolOf(core::kCloseSpec, &close),
    core::toolOf(core::kRunScriptSpec, &runScript),
    core::toolOf(core::kSetGeneralNotesSpec, &setGeneralNotes),
    core::toolOf(core::kExportPdfSpec, &exportPdf),
    core::toolOf(core::kQuitSpec, &quit),
};

}

std::span<const core::Tool> table() { return kTools; }

}
