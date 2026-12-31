#pragma once

// 任意の Python を実行するツール（run_script）の内 SDK に依存しない部分（docs/plugin/tools.md
// 「run_script」）。引数の検査・検証の順序・利用者のソースを包む Python（包み）・包みが出力する
// 結果の解釈・Error Output の比較・結果と失敗の形式をここに配置し、SDK の呼び出しは
// ScriptEngine（src/tools/Script.cpp が SDK で実装する）から受け取るため、無 SDK でテストできる。
// 根拠は SDK リファレンスの Findings「Script Execution」。

#include "core/DocumentTools.h"
#include "core/Json.h"
#include "core/Serve.h"

#include <cstddef>
#include <cstdint>
#include <string>
#include <string_view>

namespace VwCli::core {

// 種類は
// Write（スクリプトが何を変更するかを判別できないため、変更するものとして扱う。占有の中でのみ
// 呼び出せる）。
inline constexpr ToolSpec kRunScriptSpec{
    "run_script",
    "名指した図面を前面にして、source の Python を実行する（vs.* が作用するのはその図面）。"
    "print した内容を stdout・stderr で返す。構文エラー・捕捉されない例外・0 以外の sys.exit は "
    "internal（reason は script_error）で失敗し、detail に種類・行番号・理由を載せる。"
    "vs.* の失敗は例外にならず成功として返るため、失敗した vs.* の行・関数の名前・回数を vs_errors "
    "で、"
    "Vectorworks の Error Output が更新されたらその内容を error_output で返す（vs_errors が"
    "無いことを確認する）。実行した変更は取り消し 1 回で全て戻る"
    "（図面を変更しなければ取り消しの段を積まない）",
    R"({"type":"object","properties":{)"
    R"("document":{"type":"string","description":"図面のパス（documents の path）"},)"
    R"("ref":{"type":"integer","minimum":0,"description":"図面の識別子（documents の ref）。指定すると document と ref が共に一致する図面に作用する（path が他の図面と重複する図面・path が空の図面も指定できる）"},)"
    R"("source":{"type":"string","description":"Python のソース（UTF-8）"}},)"
    R"("required":["document","source"],"additionalProperties":false})",
    ToolKind::Write};

// 失敗の detail の reason（docs/plugin/tools.md）。
inline constexpr std::string_view kScriptError = "script_error";
inline constexpr std::string_view kScriptNotRun = "script_not_run";

// kRunScriptUndoName は run_script が開く undo の記録の名前（ステータスバーの「取り消し: <名前>」に
// 表示される）。CLI のコマンド名と揃えるため、版（VWCLI_EDITION。CMake の VW_EDITION）を含める
// （2025 は vw2025: run_script。docs/plugin/editions.md）。
#ifndef VWCLI_EDITION
#error "VWCLI_EDITION is not defined (CMakeLists.txt defines it from VW_EDITION)"
#endif
inline constexpr std::string_view kRunScriptUndoName = "vw" VWCLI_EDITION ": run_script";
// 版の値の誤り（引用符の欠落など）を、テストを実行しない 2025 のプラグインのビルドでも検出する。
// 比較には compare を使用する（SDK のヘッダが const char* との等号を多重定義しており、
// プラグインのビルドでは == が曖昧になる）。
static_assert(kRunScriptUndoName.compare("vw2026: run_script") == 0 ||
              kRunScriptUndoName.compare("vw2025: run_script") == 0);

// kResultMarker は包みが結果の JSON の行の先頭に付ける印。
inline constexpr std::string_view kResultMarker = "VW2026_RUN_SCRIPT_RESULT ";

// kMaxOutputBytes は結果に含める stdout・stderr・error_output のそれぞれの上限（UTF-8 の文字の
// 境界で切り詰め、<名前>_truncated を真で含める）。応答に上限は無いが、print を繰り返すスクリプトで
// 応答のファイルが際限なく大きくならないように。
inline constexpr std::size_t kMaxOutputBytes = std::size_t{1} << 20;

// Error Output のファイルの名前（ユーザーフォルダの直下。Findings「Script Execution」の
// 「VectorScript」「Windows」）。プラグインが OS で選択する。
inline constexpr std::string_view kErrorOutputMac = "Error Output";
inline constexpr std::string_view kErrorOutputWindows = "ErrorOut.txt";

// EngineRun は包みを 1 回実行した結果。
struct EngineRun {
	// ScriptContext_Begin・ScriptContext_RunEx の戻り値（VCOMError。0 は成功）。
	std::uint32_t begin = 0;
	std::uint32_t run = 0;
	// ScriptContext_Begin に渡したロガーが受け取った stdout・stderr（UTF-8）。
	std::string out;
	std::string err;
};

// ScriptEngine は Python の実行と undo の記録に作用するインターフェース。1
// 回のツールの実行の中でのみ 使用する。
class ScriptEngine {
public:
	virtual ~ScriptEngine() = default;
	// run は Python の source を ScriptContext_Begin → ScriptContext_RunEx で実行する。Python の
	// エンジンを取得できなければ例外を送出する。
	virtual EngineRun run(const std::string &source) = 0;
	// beginUndo は前面の図面に undo の記録を開く（SetUndoMethod(kUndoSwapObjects) と
	// NameUndoEvent）。
	virtual void beginUndo(std::string_view name) = 0;
	// endUndo は前面の図面の undo の記録が開いていれば閉じる（IsCurrentlyBuildingAnUndoEvent と
	// EndUndoEvent。スクリプトが取り消しを実行すると記録は既に閉じている）。
	virtual void endUndo() = 0;
	// errorOutputPath は Error Output のパス（ユーザーフォルダに kErrorOutputMac か
	// kErrorOutputWindows を連結したもの）。取得できなければ空。
	virtual std::string errorOutputPath() = 0;
};

// UndoGuard は undo の記録を開き、いずれの経路で抜けても閉じる（要求 1 件で undo 1 つ。
// docs/plugin/bridge.md「ツールの一覧」）。close を呼び出さずに抜けたら（例外で抜けた場合も）、
// 破棄する際に閉じる。破棄する際は例外を送出しない。
class UndoGuard {
public:
	UndoGuard(ScriptEngine &engine, std::string_view name) : engine_(engine) {
		engine_.beginUndo(name);
	}
	UndoGuard(const UndoGuard &) = delete;
	UndoGuard &operator=(const UndoGuard &) = delete;
	~UndoGuard() {
		if (closed_) {
			return;
		}
		try {
			engine_.endUndo();
		} catch (...) {
			// 抜ける理由の例外を差し替えない。
			return;
		}
	}

	void close() {
		closed_ = true;
		engine_.endUndo();
	}

private:
	ScriptEngine &engine_;
	bool closed_ = false;
};

// base64 は data を base64（RFC 4648。パディングあり）にする。
std::string base64(std::string_view data);

// wrapScript は利用者のソースを包む Python を返す。ソースは base64
// で埋め込み（ScriptContext_AddVariable は改行を渡せない）、compile / exec
// で実行し、構文エラー・SystemExit（捕捉しないと Vectorworks が
// 停止する）・その他の例外を捕捉する。sys.stdout・sys.stderr を差し替えて出力を集め、最後に
// kResultMarker に続けて 1 行の JSON（ASCII）を元の stdout へ書き出す。
std::string wrapScript(std::string_view source);

// stripWrapperFrames は stderr から包みの枠（呼び出しの履歴の内、包みのモジュールの _vw_run の
// 呼び出しと、その中の exec の 2 行・vs の代理の関数の 1 行）を除く。vs.*
// に型の合わない引数を渡すと、Vectorworks は 例外を送出せずに、その時点の呼び出しの履歴を
// sys.stderr（包みの StringIO）へ書き込むため、
// 利用者のソースの枠（<script>）の前後に包みの枠が並ぶ（#179）。除くのは、行の先頭から始まり、
// 包みの行番号と関数名が一致するもののみとする（利用者の出力を誤って除かないように）。
std::string stripWrapperFrames(std::string_view text);

// truncateUtf8 は text を max バイト以下に、UTF-8 の文字の境界で切り詰める。切り詰めたら真。
bool truncateUtf8(std::string &text, std::size_t max);

Json runScript(const Json &args, Documents &docs, ScriptEngine &engine, ToolStatus &status);

}
