#pragma once

// 一般注記（Vectorworks のプラグインオブジェクト「General Notes」）を読み取る general_notes と、
// 作成・変更する set_general_notes の内 SDK に依存しない部分（docs/plugin/tools.md「一般注記」）。
// 引数の検査・手順・結果の形式をここに配置する。図面には、プラグインに内蔵した固定の Python を
// ScriptEngine（run_script と同じ）で実行して作用する。本文の保存場所と書き込みの方法は、vs.* で
// 測定したもののみが確認されているため（SDK リファレンスの Findings「General Notes」）。

#include "core/DocumentTools.h"
#include "core/Json.h"
#include "core/ScriptTools.h"
#include "core/Serve.h"

#include <array>
#include <functional>
#include <string>
#include <string_view>
#include <vector>

namespace VwCli::core {

inline constexpr ToolSpec kGeneralNotesSpec{
    "general_notes",
    "前面の図面の一般注記（番号付きの注記のリスト）を全て返す（グループ・シンボル定義・"
    "ビューポートの注釈の中のものを含む）。識別子 uuid・場所・タイトル・注記の本文と、表示の設定。"
    "長さを数値のみで表示しない図面（フィート・インチなど）では、width・indent が null か"
    "換算した値になることがある",
    R"({"type":"object","properties":{},"additionalProperties":false})", ToolKind::Read};

inline constexpr ToolSpec kSetGeneralNotesSpec{
    "set_general_notes",
    "指定した図面の一般注記を変更するか（uuid を指定）、新たに作成する（layer を指定）。"
    "notes は注記の本文の全体を、その順に置き換える。省略した引数の項目は変更しない。"
    "実行した変更は取り消し 1 回で全て戻る",
    R"({"type":"object","properties":{)"
    R"("document":{"type":"string","description":"図面のパス（documents の path）"},)"
    R"("ref":{"type":"integer","minimum":0,"description":"図面の識別子（documents の ref）。指定すると document と ref が共に一致する図面に作用する（path が他の図面と重複する図面・path が空の図面も指定できる）"},)"
    R"("uuid":{"type":"string","description":"変更する一般注記（general_notes の uuid）。layer とはいずれか一方のみを指定する"},)"
    R"("layer":{"type":"string","description":"作成する先のレイヤの名前（layers の name）。x・y・width・notes も必須になる"},)"
    R"("x":{"type":"number","description":"挿入点（左上）の X（図面の単位。作成する場合のみ）"},)"
    R"("y":{"type":"number","description":"挿入点（左上）の Y（図面の単位。作成する場合のみ）"},)"
    R"("title":{"type":"string","description":"タイトル。空にするとタイトルの行を表示しない"},)"
    R"("notes":{"type":"array","items":{"type":"string","minLength":1},"description":"注記の本文（この順に番号が付く。改行は \n）。空の配列は全て削除する"},)"
    R"("display":{"type":"string","enum":["Numbers","NumbersWithoutDot","NumbersPreSuf","NumbersPreSufWithoutDot","Letters","LettersWithoutDot","LettersPreSuf","LettersPreSufWithoutDot","DescrFromDB","DescrFromDBWithoutDot"],"description":"番号の表示形式"},)"
    R"("prefix":{"type":"string","description":"番号の前に付ける文字列（display が PreSuf を含む場合のみ表示される）"},)"
    R"("suffix":{"type":"string","description":"番号の後に付ける文字列（同上）"},)"
    R"("alignment":{"type":"string","enum":["Left","Center","Right","Justify"],"description":"本文の位置揃え"},)"
    R"("columns":{"type":"integer","minimum":1,"maximum":4,"description":"段の数"},)"
    R"("width":{"type":"number","exclusiveMinimum":0,"description":"1 段の幅（図面の単位）"},)"
    R"("indent":{"type":"number","exclusiveMinimum":0,"description":"番号から本文までの幅（図面の単位）"},)"
    R"("title_size":{"type":"number","exclusiveMinimum":0,"description":"タイトルの文字の、用紙の上での大きさ（mm）"},)"
    R"("text_size":{"type":"number","exclusiveMinimum":0,"description":"本文の文字の、用紙の上での大きさ（mm）"}},)"
    R"("required":["document"],"additionalProperties":false})",
    ToolKind::Write};

// General Note Display・HorizontalTextAlignment に書き込めるキー。一覧に無い値も Vectorworks は
// 拒否せずに保存するため、プラグインが検証する（Findings「General Notes」）。
inline constexpr std::array<std::string_view, 10> kNoteDisplays{
    "Numbers",     "NumbersWithoutDot",    "NumbersPreSuf", "NumbersPreSufWithoutDot",
    "Letters",     "LettersWithoutDot",    "LettersPreSuf", "LettersPreSufWithoutDot",
    "DescrFromDB", "DescrFromDBWithoutDot"};
inline constexpr std::array<std::string_view, 4> kNoteAlignments{"Left", "Center", "Right",
                                                                 "Justify"};
inline constexpr int kMaxNoteColumns = 4;

// 失敗の detail の reason（docs/plugin/tools.md）。
inline constexpr std::string_view kNotCreated = "not_created";

// kSetGeneralNotesUndoName は undo の記録の名前（kRunScriptUndoName と同じ規則）。
inline constexpr std::string_view kSetGeneralNotesUndoName =
    "vw" VWCLI_EDITION ": set_general_notes";

// kNotesMarker は内蔵の Python が結果の JSON の行の先頭に付ける印。
inline constexpr std::string_view kNotesMarker = "VW2026_GENERAL_NOTES_RESULT ";

// notesScript は request（"op" が read・write・geometry のいずれか）を実行する Python。
std::string notesScript(const Json &request);

Json generalNotes(const Json &args, Documents &docs, ScriptEngine &engine, ToolStatus &status);
// LayerNames は、前面の図面の、参照で取り込まれたレイヤの名前を返す関数。
using LayerNames = std::function<std::vector<std::string>()>;

Json setGeneralNotes(const Json &args, Documents &docs, ScriptEngine &engine,
                     const LayerNames &referencedLayers, ToolStatus &status);

}
