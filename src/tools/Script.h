#pragma once

// run_script の SDK の側（Script.cpp）。図面の一覧と前面の切り替えは図面を操作するツールと同じ
// SdkDocuments（Documents.cpp）を使用するため、ツールの関数（tools::runScript）は Documents.cpp に
// 配置し、Python のエンジンと undo の記録はここから渡す。

#include "core/DocumentTools.h"
#include "core/Json.h"
#include "core/Serve.h"

namespace VwCli::tools {

// runScriptIn は docs の図面で core::runScript を、SDK の ScriptEngine で実行する。
core::Json runScriptIn(const core::Json &args, core::Documents &docs, core::ToolStatus &status);

// generalNotesIn・setGeneralNotesIn は core の同じ名前の関数を、run_script と同じ ScriptEngine で
// 実行する。
core::Json generalNotesIn(const core::Json &args, core::Documents &docs, core::ToolStatus &status);
core::Json setGeneralNotesIn(const core::Json &args, core::Documents &docs,
                             core::ToolStatus &status);

}
