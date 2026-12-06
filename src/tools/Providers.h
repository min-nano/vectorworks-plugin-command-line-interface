#pragma once

// 他のプラグイン（提供者）のルーチンの登録の読み取りと呼び出し（core::ProviderLink の SDK の側。
// docs/plugin/interop.md）。

#include "core/Interop.h"

namespace VwCli::tools {

// providerLink は Vectorworks に登録されたプラグインライブラリルーチンを読み、CallPluginLibrary で
// 呼ぶ口。状態を持たない（要求のたびに登録を読む）。
core::ProviderLink &providerLink();

}
