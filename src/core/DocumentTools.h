#pragma once

// 図面を操作するツール（documents・open・activate・save・close・export_pdf）の内 SDK
// に依存しない部分
// （docs/plugin/tools.md「図面を操作するツール」・「export_pdf」）。引数の検査・検証の順序（引数の
// 形式 → no_document → 指定する図面 → 状態）・保存先の検証・前面を戻す手順・結果の形式をここに
// 配置し、SDK の呼び出しは Documents と SheetPdf（src/tools/Documents.cpp が SDK で実装する）から
// 受け取るため、無 SDK でテストできる。

#include "core/Args.h"
#include "core/Json.h"
#include "core/SaveTarget.h"
#include "core/Serve.h"

#include <cstddef>
#include <cstdint>
#include <functional>
#include <optional>
#include <string>
#include <string_view>
#include <vector>

namespace VwCli::core {

// ツールの一覧の行（種類を含む。src/tools/ToolTable.cpp はこれを使用する）。save・close は図面の
// ファイルやウィンドウに作用する App（占有の中でのみ呼び出せる。Read で登録すると占有なしで
// 保存・閉じることができる）。
inline constexpr ToolSpec kDocumentsSpec{
    "documents",
    "開いている図面の一覧（名前・パス・ディスクのファイルに結び付いていないか・識別子 "
    "ref・前面か）を返す",
    R"({"type":"object","properties":{},"additionalProperties":false})", ToolKind::Read};

inline constexpr ToolSpec kSaveSpec{
    "save",
    "指定した図面を to の新しいパスへ保存する（上書き保存はしない。"
    "既存のファイル・開いている図面のパスは拒否する）。"
    "保存すると図面のパスは to へ移り、前面の図面は保存の前に戻す",
    R"({"type":"object","properties":{)"
    R"("document":{"type":"string","description":"図面のパス（documents の path）"},)"
    R"("ref":{"type":"integer","minimum":0,"description":"図面の識別子（documents の ref）。指定すると document と ref が共に一致する図面に作用する（path が他の図面と重複する図面・path が空の図面も指定できる）"},)"
    R"("to":{"type":"string","description":"保存先の新しいパス（絶対パス。拡張子は .vwx）"}},)"
    R"("required":["document","to"],"additionalProperties":false})",
    ToolKind::App};

inline constexpr ToolSpec kCloseSpec{
    "close",
    "指定した図面を、保存の確認を表示せずに閉じる（保存せず、未保存の変更は破棄する）。最後の"
    "図面を閉じたら、Vectorworks の中に残存した閉じた図面も破棄する（変更も破棄する。ファイルは"
    "削除しない）。破棄しきれなければ、成功のまま結果に closed_documents_remain:true を含める",
    R"({"type":"object","properties":{)"
    R"("document":{"type":"string","description":"図面のパス（documents の path）"},)"
    R"("ref":{"type":"integer","minimum":0,"description":"図面の識別子（documents の ref）。指定すると document と ref が共に一致する図面に作用する（path が他の図面と重複する図面・path が空の図面も指定できる）"}},)"
    R"("required":["document"],"additionalProperties":false})",
    ToolKind::App};

// open・activate は図面の内容を変更せず、Vectorworks のウィンドウ（開いている図面と前面）を変更する
// App。開く・切り替えるは undo
// の記録を開かない（Findings「Documents」の「文書を開く・切り替える操作は undo
// イベントを開かない」）。
inline constexpr ToolSpec kOpenSpec{
    "open",
    "path の図面（.vwx）を開いて前面にする。.sta を渡すとそれを元にした無題の図面を、path を"
    "省略すると空の無題の図面を開く。既に開いている図面のパスは拒否する（activate で前面にする）。"
    "開いた後の最初の描画が完了するまで、次の呼び出しは長く待たされる",
    R"({"type":"object","properties":{)"
    R"("path":{"type":"string","description":"開く図面のパス（絶対パス。拡張子は .vwx か .sta）"}},)"
    R"("additionalProperties":false})",
    ToolKind::App};

inline constexpr ToolSpec kActivateSpec{
    "activate", "指定した図面を前面にする（読み取りツールが読み取る図面になる）。前面は戻さない",
    R"({"type":"object","properties":{)"
    R"("document":{"type":"string","description":"図面のパス（documents の path）"},)"
    R"("ref":{"type":"integer","minimum":0,"description":"図面の識別子（documents の ref）。指定すると document と ref が共に一致する図面に作用する（path が他の図面と重複する図面・path が空の図面も指定できる）"}},)"
    R"("required":["document"],"additionalProperties":false})",
    ToolKind::App};

// export_pdf はファイルに書き込む App。書き出しに伴う古いビューポートなどの更新は取り消しの対象に
// ならないため、図面の内容の変更に含めない（docs/protocol.md「予約ツール」）。
inline constexpr ToolSpec kExportPdfSpec{
    "export_pdf",
    "名指した図面のシートレイヤを、sheets の順に 1 枚 1 頁で to の新しい PDF へ書き出す"
    "（ダイアログを表示しない。既存のファイルは拒否する）。前面の図面は書き出した後に戻す",
    R"({"type":"object","properties":{)"
    R"("document":{"type":"string","description":"図面のパス（documents の path）"},)"
    R"("ref":{"type":"integer","minimum":0,"description":"図面の識別子（documents の ref）。指定すると document と ref が共に一致する図面に作用する（path が他の図面と重複する図面・path が空の図面も指定できる）"},)"
    R"("sheets":{"type":"array","items":{"type":"string"},"minItems":1,)"
    R"("description":"シートレイヤの名前（layers の kind が sheet の name）。この順に頁が並ぶ"},)"
    R"("to":{"type":"string","description":"書き出す先の新しいパス（絶対パス。拡張子は .pdf）"}},)"
    R"("required":["document","sheets","to"],"additionalProperties":false})",
    ToolKind::App};

// 失敗の detail の reason（docs/plugin/tools.md）。
inline constexpr std::string_view kDocumentAmbiguous = "document_ambiguous";
inline constexpr std::string_view kSaveFailed = "save_failed";
inline constexpr std::string_view kNotClosed = "not_closed";
inline constexpr std::string_view kExportFailed = "export_failed";
inline constexpr std::string_view kUndoEventOpen = "undo_event_open";
inline constexpr std::string_view kAlreadyOpen = "already_open";
inline constexpr std::string_view kTooManyDocuments = "too_many_documents";
inline constexpr std::string_view kPathCheckFailed = "path_check_failed";
inline constexpr std::string_view kNotOpened = "not_opened";

// kWindowsMaxDocuments は Windows の Vectorworks が開いていられる図面の数。9 枚目を開くと
// OpenDocumentPath(..., false) でも警告（OK のみ）を表示して停止するため、open はこの数が開いて
// いれば開かずに拒否する（Findings「Documents」の「開いていられる図面は 8 枚まで」）。mac の上限は
// 計測されていないため、mac では検証しない。
inline constexpr std::size_t kWindowsMaxDocuments = 8;

// close の結果に、閉じた図面が内部に残存して後処理できなかった場合のみ真で含めるフィールド
// （docs/plugin/tools.md「close」）。
inline constexpr std::string_view kClosedDocumentsRemainField = "closed_documents_remain";

// kMaxClosedRemnants は clearClosedDocuments が CloseDocument を呼び出す回数の上限。残存した図面は
// 1 回で 1 枚削除される（Findings「Documents」の「閉じた図面が残り、終了で保存の確認が出る」）
// ため、常駐の間に蓄積しうる枚数より十分に大きく、受付処理を長時間停止させない数とする。
inline constexpr int kMaxClosedRemnants = 64;

// OpenDocument は GetOpenFilesList の 1 つの項目。
struct OpenDocument {
	// fpFileID の GetFileFullPath（UTF-8。正規化しない）。
	std::string path;
	// fIsInMemoryOnly。
	bool untitled = false;
	// fIsActive。
	bool active = false;
	// fFileRef（SwitchToOpenFile のキー）。
	std::int32_t ref = 0;
};

// DocumentSpec は図面を指定する引数: document（documents の path。必須）と ref（documents の
// ref。省略できる）。ref を指定すると、ref と path が共に一致する図面のみを対象とする。ref は
// 同一の起動の中で閉じた図面のものが使い直されないため、閉じた後に渡されても別の図面を指さない。
// 起動をまたいだ値は別の図面に付きうるため、path と組で照合する（SDK リファレンス Findings
// 「Documents」の「GetOpenFilesList と fileRef」）。
struct DocumentSpec {
	std::string path;
	std::optional<std::int32_t> ref;
};

// readDocument は引数 document と ref を読み取る（誤りは reader に記録する）。
DocumentSpec readDocument(args::Reader &reader);

// Documents は開いている図面に作用するインターフェース。1 回のツールの実行の中でのみ使用する。
class Documents {
public:
	virtual ~Documents() = default;
	// list は GetOpenFilesList の項目をその順序で返す。
	virtual std::vector<OpenDocument> list() = 0;
	// switchTo は SwitchToOpenFile。
	virtual bool switchTo(std::int32_t ref) = 0;
	// saveActive は前面の図面を path へ保存する（SaveActiveDocumentPath）。GSError を返す（0
	// は成功）。
	virtual std::uint32_t saveActive(const std::string &path) = 0;
	// closeActive は前面の図面を、保存の確認を表示せずに閉じる（CloseDocument。戻り値は信頼
	// できないため返さない）。一覧が空の場合に呼ぶと、内部に残存した閉じた図面（残存した図面）を
	// 1 枚削除する（Findings「Documents」の「閉じた図面が残り、終了で保存の確認が出る」）。
	virtual void closeActive() = 0;
	// openPath は path の図面を開く（OpenDocumentPath(path, false)。空ならば nullptr を渡し、空の
	// 無題の図面を開く）。OpenDocumentPath の戻り値を返す（開いたか否かは core が一覧で判定する）。
	virtual bool openPath(const std::optional<std::string> &path) = 0;
	// hasActive は GetActiveDocument が真か。一覧が空であるのに真ならば、残存した図面が存在する
	// （同一の節）。
	virtual bool hasActive() = 0;
};

// SheetPdf は前面の図面のシートレイヤを PDF に書き出すインターフェース（IExportPDF。Findings
// 「PDF Export」）。1 回のツールの実行の中でのみ使用する。
class SheetPdf {
public:
	// Layer は前面の図面のレイヤの名前と、シートレイヤ（ovLayerType が 2）か否か。
	struct Layer {
		std::string name;
		bool sheet = false;
	};

	virtual ~SheetPdf() = default;
	// layers は前面の図面の全てのレイヤ（デザインレイヤを含む）を列の順に返す（同じ名前の
	// レイヤが 2 枚以上あることを検出するため）。
	virtual std::vector<Layer> layers() = 0;
	// undoEventOpen は前面の図面に undo イベントが開いているか
	// （IsCurrentlyBuildingAnUndoEvent）。
	virtual bool undoEventOpen() = 0;
	// open は利用者の書き出しの設定を退避し、書き出す設定（fOpenInViewer を偽・
	// eWholeAreaAsOnePage）にし、自身の undo イベントを開いてから path の PDF を開く
	// （OpenPDFDocument）。VCOMError を返す（0 は成功）。失敗した場合は undo イベントを破棄し、
	// 設定を戻してから返す。例外を送出する場合も、開いた undo イベントは送出する前に破棄する
	// （書き出す図面が前面にある間に。close も同様）。
	virtual std::uint32_t open(const std::string &path) = 0;
	// page は開いた PDF にシート sheet の頁を追加する（ExportPDFPages）。VCOMError を返す。
	virtual std::uint32_t page(const std::string &sheet) = 0;
	// close は PDF を閉じて書き終え（ClosePDFDocument）、open で開いた undo イベントを破棄し
	// （EndAndRemoveUndoEvent）、退避した設定を戻す。open が成功した場合にのみ、1 回呼び出す。
	// VCOMError（ClosePDFDocument の戻り値）を返す。
	virtual std::uint32_t close() = 0;
};

// SaveEnvironment は save と export_pdf の書き出す先の検証に使用する規則と関数（プラグインは to の
// 形式の規則に save_target::kNativeForm を、比較の方法に path_compare::equivalent を渡す）。
struct SaveEnvironment {
	save_target::FormCheck form = nullptr;
	save_target::Checks checks;
};

// OpenEnvironment は open の path の検証に使用する規則と関数（プラグインは
// save と同じ save_target::kNativeForm・path_compare::equivalent と、
// save_target::probeParent・save_target::identify と、Windows では
// kWindowsMaxDocuments を渡す）。
struct OpenEnvironment {
	save_target::FormCheck form = nullptr;
	// same は開いている図面のパスと path が一致するか（save の to_is_open と同じ比較）。
	std::function<bool(std::string_view, std::string_view)> same;
	// probe は path をファイルシステムに、リンクをたどって問い合わせる
	// （save_target::probeParent）。
	std::function<save_target::Probe(const std::string &)> probe;
	// identify はファイルの同一性（save_target::identify）。path と開いている図面のパスを比較する。
	std::function<std::optional<save_target::FileId>(const std::string &)> identify;
	// maxDocuments は開いていられる図面の数（0 ならば検証しない）。
	std::size_t maxDocuments = 0;
};

// clearClosedDocuments は、一覧が空であるのに残存した図面が存在すれば（GetActiveDocument が真）、
// CloseDocument で 1 枚ずつ削除する（先に開いた図面を、後に開いた図面が開いている間に閉じると、
// 閉じた図面が内部に残存し、終了時に保存の確認を表示する。SDK リファレンス #321）。図面が開いて
// いれば何もしない（CloseDocument はその図面を閉じるため、毎回一覧を確認する）。後処理が完了した
// （図面が開いている・残存した図面が無い）ならば真、kMaxClosedRemnants 回呼び出しても残存して
// いれば偽。
bool clearClosedDocuments(Documents &docs);

// documentName は path の最後の区切り文字より後方（documents の name）。
std::string documentName(std::string_view path);

// documentJson は図面の項目 {"name","path","untitled","ref"}（documents の結果の項目と、quit の
// documents_open の detail の項目に共通の部分）。
Json documentJson(const OpenDocument &open);

Json documents(const Json &args, Documents &docs, ToolStatus &status);
Json save(const Json &args, Documents &docs, const SaveEnvironment &environment,
          ToolStatus &status);
Json close(const Json &args, Documents &docs, ToolStatus &status);
Json openDocument(const Json &args, Documents &docs, const OpenEnvironment &environment,
                  ToolStatus &status);
Json activate(const Json &args, Documents &docs, ToolStatus &status);
Json exportPdf(const Json &args, Documents &docs, SheetPdf &pdf, const SaveEnvironment &environment,
               ToolStatus &status);

// inFront は図面を指定して作用するツールの共通の手順（save・close
// と同じ）。開いている図面が無ければ no_document、document に一致する図面が無ければ invalid_args、2
// 枚以上ならば document_ambiguous で 失敗する（ref を指定すれば、ref の図面が無い・path が
// 一致しない場合に invalid_args で失敗する）。一致すれば前面にしてから operate
// を呼び出し、いずれの経路で抜けても（operate が例外を
// 送出した場合も）前面を指定前の図面へ戻す。前面にできなければ operate を呼び出さずに internal で
// 失敗する。undone は失敗の文言の動詞（「実行し」）。operate を呼び出したら真。
bool inFront(Documents &docs, const DocumentSpec &document, std::string_view tool,
             std::string_view undone, ToolStatus &status, const std::function<void()> &operate);

}
