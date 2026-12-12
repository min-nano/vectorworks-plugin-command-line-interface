#include "core/DocumentTools.h"

#include "core/Args.h"
#include "core/Files.h"
#include "core/ReadTools.h"

#include <algorithm>
#include <exception>
#include <iterator>
#include <optional>

namespace VwCli::core {

namespace {

// Target は指定した図面と、その時点の前面の図面。
struct Target {
	// 指定した図面が 1 枚に決定したか（偽ならば status に失敗を書き込み済み）。
	bool found = false;
	OpenDocument document;
	// 指定した図面が前面でなければ、その時点の前面の図面（戻す先）。前面の図面が無ければ空。
	bool hasFront = false;
	std::int32_t front = 0;
};

// documentLabel は失敗の文言で図面を示す文字列（パスと ref）。パスが重複する図面・パスが空の図面も
// 識別できるように ref を併記する。
std::string documentLabel(const OpenDocument &open) {
	return open.path + "（ref " + std::to_string(open.ref) + "）";
}

// findTarget は document に一致する図面を 1 つ探索する。ref を指定しなければ、path が document に
// 完全に一致する図面を探索し、存在しなければ invalid_args、2 枚以上ならば internal
// （document_ambiguous）で失敗する。undone は失敗の文言の動詞（「保存し」「閉じ」）。パスを
// 読み取れなかった図面（path が空）は ref なしでは指定できないため、一致の対象から除外する（空の
// document でその図面を閉じられないように）。ref を指定すれば、ref の図面を探索し、存在しない場合と
// path が document と一致しない場合に invalid_args で失敗する（ref は図面ごとに異なるため、2 枚以上
// にはならない。path との照合は、起動をまたいで持ち回った ref が別の図面を指すことを防ぐ）。
Target findTarget(const std::vector<OpenDocument> &list, const DocumentSpec &spec,
                  std::string_view tool, std::string_view undone, ToolStatus &status) {
	Target target;
	const std::string &document = spec.path;
	std::optional<std::size_t> at;
	if (spec.ref) {
		std::int32_t ref = *spec.ref;
		at = args::findOne(
		    list, [&](const OpenDocument &open) { return open.ref == ref; }, tool,
		    [&] {
			    return "開いている図面に ref " + std::to_string(ref) +
				       " がありません（閉じたか、別の起動の値です。documents の ref "
				       "を渡してください）";
		    },
		    kDocumentAmbiguous,
		    [&](int matches) {
			    return "ref が " + std::to_string(ref) + " の図面が " + std::to_string(matches) +
				       " 枚あるので、どれも" + std::string(undone) + "ませんでした";
		    },
		    status);
		if (at && list[*at].path != document) {
			args::fail(status, ErrorCode::InvalidArgs,
			           std::string(tool) + " の引数が誤っています: ref " + std::to_string(ref) +
			               " の図面のパスは " + list[*at].path + " で、document の " + document +
			               " と一致しません（documents の path と ref を組で渡してください）");
			at.reset();
		}
	} else {
		at = args::findOne(
		    list,
		    [&](const OpenDocument &open) { return !open.path.empty() && open.path == document; },
		    tool,
		    [&] {
			    return "開いている図面に " + document +
				       " がありません（documents の path を渡してください）";
		    },
		    kDocumentAmbiguous,
		    [&](int matches) {
			    return "パスが " + document + " の図面が " + std::to_string(matches) +
				       " 枚あるので、どれも" + std::string(undone) +
				       "ませんでした（documents の ref を併せて渡すと指定できます）";
		    },
		    status);
	}
	if (!at) {
		return target;
	}
	target.found = true;
	target.document = list[*at];
	auto front = std::find_if(list.begin(), list.end(),
	                          [](const OpenDocument &open) { return open.active; });
	if (!target.document.active && front != list.end()) {
		target.hasFront = true;
		target.front = front->ref;
	}
	return target;
}

// restoreFront は前面を指定前の図面へ戻す（まだ開いていれば）。戻せなくても失敗としない。
void restoreFront(Documents &docs, const Target &target, const std::vector<OpenDocument> &after) {
	if (!target.hasFront) {
		return;
	}
	if (std::ranges::find(after, target.front, &OpenDocument::ref) != after.end()) {
		(void)docs.switchTo(target.front);
	}
}

// FrontGuard は、指定した図面を前面にしてから抜けるまでの間を受け持ち、いずれの経路で抜けても
// 前面を戻す。restore を呼び出さずに抜けたら（例外で抜けた場合も）、破棄する際に現在の一覧で
// 戻す（利用者の前面の図面が変わったまま残らないように）。破棄する際は例外を送出しない
// （一覧を読み取れなければ戻さない）。
class FrontGuard {
public:
	FrontGuard(Documents &docs, const Target &target) : docs_(docs), target_(target) {}
	FrontGuard(const FrontGuard &) = delete;
	FrontGuard &operator=(const FrontGuard &) = delete;
	~FrontGuard() {
		if (restored_ || !target_.hasFront) {
			return;
		}
		try {
			restoreFront(docs_, target_, docs_.list());
		} catch (...) {
			// 戻せなくても失敗としない（restoreFront と同じ）。抜ける理由の例外を差し替えない。
			return;
		}
	}

	// restore は after（読み直した一覧）で前面を戻す。1 度のみ戻す（破棄する際に戻し直さない）。
	void restore(const std::vector<OpenDocument> &after) {
		restored_ = true;
		restoreFront(docs_, target_, after);
	}

private:
	Documents &docs_;
	const Target &target_;
	bool restored_ = false;
};

// bringForward は指定した図面を前面にする（前面ならば何もしない）。SwitchToOpenFile の戻り値のみを
// 信頼せず、切り替えた後の一覧で前面が指定した図面になったことを確認する（前面が変わらないまま
// 保存・閉じるを呼び出すと、利用者の別の図面に作用する。CLAUDE.md の 5）。前面にできなければ、
// 前面を戻してから internal で失敗する。
bool bringForward(Documents &docs, const Target &target, FrontGuard &guard, ToolStatus &status) {
	if (target.document.active) {
		return true;
	}
	bool switched = docs.switchTo(target.document.ref);
	std::vector<OpenDocument> after = docs.list();
	bool front = switched && std::any_of(after.begin(), after.end(), [&](const OpenDocument &open) {
		             return open.active && open.ref == target.document.ref &&
					        open.path == target.document.path;
	             });
	if (front) {
		return true;
	}
	guard.restore(after);
	args::fail(status, ErrorCode::Internal,
	           "図面 " + documentLabel(target.document) +
	               " を前面にできませんでした（SwitchToOpenFile）");
	return false;
}

// exportFailed は書き出しの失敗（internal。reason は export_failed）。step は失敗した段
// （open・page・close・file）。
void exportFailed(ToolStatus &status, std::string message, std::string_view step, Json detail) {
	detail.set("reason", Json::string(std::string(kExportFailed)));
	detail.set("step", Json::string(std::string(step)));
	args::fail(status, ErrorCode::Internal, std::move(message), std::move(detail));
}

// exportFront は前面にした図面のシートレイヤの名前を検証し、書き出す先の状態を検証してから書き出す
// （export_pdf の検証の順序の 3 の残りと 4、書き出し）。前面は呼び出し元が戻す。
Json exportFront(const std::string &document, const std::vector<std::string> &sheets,
                 const std::string &to, const std::string &parent, SheetPdf &pdf,
                 const SaveEnvironment &environment, ToolStatus &status) {
	// 存在しない名前を渡すと、ExportPDFPages は失敗を返し、頁の欠落した PDF が残るため、書き出す
	// 前に全てを検証する（Findings「PDF Export」の「失敗の見え方」）。デザインレイヤの名前も
	// 拒否する。
	// 同じ名前のレイヤが 2 枚以上あれば、ExportPDFPages がいずれを書き出すかを定められないため、
	// 読み取りツールの layer と同じく internal（layer_ambiguous）で拒否する。
	std::vector<SheetPdf::Layer> present = pdf.layers();
	for (const std::string &sheet : sheets) {
		auto missing = [&] {
			return "図面 " + document + " にシートレイヤ " + sheet +
			       " がありません（layers の kind が sheet の name を渡してください）";
		};
		std::optional<std::size_t> found = args::findOne(
		    present, [&](const SheetPdf::Layer &layer) { return layer.name == sheet; },
		    kExportPdfSpec.name, missing, kLayerAmbiguous,
		    [&](int matches) {
			    return "名前が " + sheet + " のレイヤが " + std::to_string(matches) +
				       " 枚あるため、書き出しませんでした";
		    },
		    status);
		if (!found) {
			return Json();
		}
		if (!present[*found].sheet) {
			args::fail(status, ErrorCode::InvalidArgs,
			           std::string(kExportPdfSpec.name) + " の引数が誤っています: " + missing());
			return Json();
		}
	}
	// 開いている図面は .vwx であるため、.pdf の to と比較しない（to_is_open は返さない）。
	if (!save_target::check(to, parent, {}, environment.checks, status)) {
		return Json();
	}
	// 書き出しは自身の undo イベントで囲んで破棄する（ExportPDFPages が現在のレイヤと異なるシート
	// ごとに積む「画面移動」の段を、取り消しの履歴に残さないため）。既に開いているイベントは他の
	// 処理のものであり破棄できないため、何も書き出さずに拒否する（Findings「PDF Export」の
	// 「段を残さずに書き出す」）。
	if (pdf.undoEventOpen()) {
		args::fail(status, ErrorCode::Internal,
		           "図面 " + document +
		               " に undo イベントが開いているため、書き出しませんでした（他の処理の記録を"
		               "破棄しないように）",
		           Json::object({{"reason", Json::string(std::string(kUndoEventOpen))}}));
		return Json();
	}
	std::uint32_t error = pdf.open(to);
	if (error != 0) {
		exportFailed(status,
		             "PDF を開けませんでした（OpenPDFDocument が " + std::to_string(error) +
		                 " を返した）",
		             "open", Json::object({{"vcom_error", Json::integer(error)}}));
		return Json();
	}
	std::optional<std::string> failedSheet;
	try {
		for (const std::string &sheet : sheets) {
			error = pdf.page(sheet);
			if (error != 0) {
				failedSheet = sheet;
				break;
			}
		}
	} catch (...) {
		// 開いた PDF を閉じ、設定を戻してから、Server に internal で応答させる。
		std::exception_ptr reason = std::current_exception();
		try {
			(void)pdf.close();
		} catch (...) {
			// 閉じる処理が例外を送出しても、抜ける理由の例外を差し替えない（FrontGuard と同じ）。
			std::rethrow_exception(reason);
		}
		throw;
	}
	std::uint32_t closed = pdf.close();
	// 途中で失敗しても、書き込みの途中の PDF は削除しない（CLAUDE.md の 9）。
	if (failedSheet) {
		Json detail = Json::object(
		    {{"sheet", Json::string(*failedSheet)}, {"vcom_error", Json::integer(error)}});
		std::string closeFailure;
		// 閉じることにも失敗した場合は、その戻り値も返す（段階は先に失敗した page とする）。
		if (closed != 0) {
			detail.set("close_vcom_error", Json::integer(closed));
			closeFailure = "。PDF を閉じることにも失敗しました（ClosePDFDocument が " +
			               std::to_string(closed) + " を返した）";
		}
		exportFailed(status,
		             "シート " + *failedSheet + " を書き出せませんでした（ExportPDFPages が " +
		                 std::to_string(error) + " を返した）" + closeFailure + "。" + to +
		                 " に書き込みの途中の PDF が残っている可能性があります",
		             "page", std::move(detail));
		return Json();
	}
	if (closed != 0) {
		exportFailed(status,
		             "PDF を書き終えられませんでした（ClosePDFDocument が " +
		                 std::to_string(closed) + " を返した）。" + to +
		                 " に書き込みの途中の PDF が残っている可能性があります",
		             "close", Json::object({{"vcom_error", Json::integer(closed)}}));
		return Json();
	}
	// 戻り値が成功でもファイルが作成されない場合があるため、書き終えた後に確認する（同じ節）。
	save_target::Probe written = environment.checks.to(to);
	if (written.entry != save_target::Entry::File) {
		Json detail = Json::object();
		if (written.entry == save_target::Entry::Failed) {
			detail.set("os_error", Json::integer(written.osError));
		}
		exportFailed(status, "書き出しは成功を返しましたが、" + to + " にファイルがありません",
		             "file", std::move(detail));
		return Json();
	}
	return Json::object({{"document", Json::string(document)},
	                     {"path", Json::string(to)},
	                     {"pages", Json::integer(static_cast<std::int64_t>(sheets.size()))}});
}

}

bool clearClosedDocuments(Documents &docs) {
	for (int cleared = 0;; ++cleared) {
		if (!docs.list().empty() || !docs.hasActive()) {
			return true;
		}
		if (cleared == kMaxClosedRemnants) {
			return false;
		}
		docs.closeActive();
	}
}

DocumentSpec readDocument(args::Reader &reader) {
	DocumentSpec spec;
	spec.path = reader.requiredString("document");
	std::optional<std::int64_t> ref = reader.integer("ref", 0, kMaxIntegerArg);
	if (ref) {
		spec.ref = static_cast<std::int32_t>(*ref);
	}
	return spec;
}

std::string documentName(std::string_view path) {
	for (std::size_t at = path.size(); at > 0; --at) {
		if (files::isSeparator(path[at - 1])) {
			return std::string(path.substr(at));
		}
	}
	return std::string(path);
}

Json documentJson(const OpenDocument &open) {
	return Json::object({{"name", Json::string(documentName(open.path))},
	                     {"path", Json::string(open.path)},
	                     {"untitled", Json::boolean(open.untitled)},
	                     {"ref", Json::integer(open.ref)}});
}

Json documents(const Json &args, Documents &docs, ToolStatus &status) {
	args::Reader reader(args, kDocumentsSpec.name, status);
	reader.onlyKnown({});
	if (!reader.ok()) {
		return Json();
	}
	Json list = Json::array();
	for (const OpenDocument &open : docs.list()) {
		Json item = documentJson(open);
		item.set("active", Json::boolean(open.active));
		list.push(std::move(item));
	}
	return args::listResult("documents", std::move(list));
}

Json save(const Json &args, Documents &docs, const SaveEnvironment &environment,
          ToolStatus &status) {
	// 1. 引数の形式（to の形式を含む）。
	args::Reader reader(args, kSaveSpec.name, status);
	reader.onlyKnown({"document", "ref", "to"});
	DocumentSpec spec = readDocument(reader);
	const std::string &document = spec.path;
	std::string to = reader.requiredString("to");
	if (!reader.ok()) {
		return Json();
	}
	std::string problem;
	std::optional<std::string> checked = environment.form(to, save_target::kVwxExtension, problem);
	if (!checked) {
		args::fail(status, ErrorCode::InvalidArgs, "save の引数が誤っています: " + problem);
		return Json();
	}
	std::string parent = std::move(*checked);
	// 2. 図面が存在しない。
	std::vector<OpenDocument> before = docs.list();
	if (before.empty()) {
		args::noDocument(status);
		return Json();
	}
	// 3. 指定する図面。
	Target target = findTarget(before, spec, kSaveSpec.name, "保存し", status);
	if (!target.found) {
		return Json();
	}
	// 4. 保存先の状態（前面を切り替える前に拒否する）。
	std::vector<std::string> openPaths;
	std::ranges::transform(before, std::back_inserter(openPaths), &OpenDocument::path);
	if (!save_target::check(to, parent, openPaths, environment.checks, status)) {
		return Json();
	}
	// ここから抜けるまで、いずれの経路でも前面を戻す（保存を呼び出せずに例外を送出した・一覧を読み取れずに
	// 例外を送出した場合も。送出した例外は Server が internal で応答する）。
	FrontGuard guard(docs, target);
	if (!bringForward(docs, target, guard, status)) {
		return Json();
	}
	std::uint32_t error = docs.saveActive(to);
	// 結果の path は、保存の直後に前面になっている項目から、前面を戻す前に読み取る。
	std::vector<OpenDocument> after = docs.list();
	auto active = std::ranges::find_if(after, &OpenDocument::active);
	const bool saved = active != after.end();
	std::string path = saved ? active->path : std::string();
	// 成否に関わらず前面を戻す。
	guard.restore(after);
	if (error != 0) {
		args::fail(status, ErrorCode::Internal,
		           "保存できませんでした（SaveActiveDocumentPath が " + std::to_string(error) +
		               " を返した）",
		           Json::object({{"reason", Json::string(std::string(kSaveFailed))},
		                         {"gs_error", Json::integer(error)}}));
		return Json();
	}
	if (!saved) {
		args::fail(status, ErrorCode::Internal,
		           "保存しましたが、保存した後の前面の図面を一覧から読み取れませんでした");
		return Json();
	}
	return Json::object({{"document", Json::string(document)}, {"path", Json::string(path)}});
}

Json close(const Json &args, Documents &docs, ToolStatus &status) {
	args::Reader reader(args, kCloseSpec.name, status);
	reader.onlyKnown({"document", "ref"});
	DocumentSpec spec = readDocument(reader);
	if (!reader.ok()) {
		return Json();
	}
	std::vector<OpenDocument> before = docs.list();
	if (before.empty()) {
		args::noDocument(status);
		return Json();
	}
	Target target = findTarget(before, spec, kCloseSpec.name, "閉じ", status);
	if (!target.found) {
		return Json();
	}
	// ここから抜けるまで、いずれの経路でも前面を戻す（save と同じ）。
	FrontGuard guard(docs, target);
	if (!bringForward(docs, target, guard, status)) {
		return Json();
	}
	docs.closeActive();
	// 戻り値では成否が判明しないため、閉じた後の一覧で判定する。
	std::vector<OpenDocument> after = docs.list();
	guard.restore(after);
	// 閉じたか否かは ref で判定する（path が重複する図面の一方を閉じた場合も判定できるように）。
	if (std::ranges::find(after, target.document.ref, &OpenDocument::ref) != after.end()) {
		args::failWithReason(status, kNotClosed,
		                     "図面 " + documentLabel(target.document) + " が閉じませんでした");
		return Json();
	}
	// 最後の図面を閉じた場合は、閉じた順序に起因して内部に残存した図面を後処理する（残置すると、
	// 利用者がメニューで終了した場合にも、表示されない図面の保存の確認が表示される）。後処理が
	// 完了しなくても、指定した図面は閉じたため失敗とせず、結果に含めて呼び出し元に通知する（quit は
	// 終了を要求する前に再度後処理し、完了しなければ拒否する）。
	Json result = Json::object({{"closed", Json::boolean(true)}});
	if (after.empty() && !clearClosedDocuments(docs)) {
		result.set(std::string(kClosedDocumentsRemainField), Json::boolean(true));
	}
	return result;
}

namespace {

// extensionOf は open の path の拡張子の規則（.sta で終われば .sta、それ以外は .vwx として検証し、
// .vwx でも .sta でもなければ形式の規則が .vwx でないとして拒否する）。
std::string_view extensionOf(std::string_view path) {
	std::string_view ext = save_target::kStaExtension;
	if (path.size() < ext.size()) {
		return save_target::kVwxExtension;
	}
	std::string_view tail = path.substr(path.size() - ext.size());
	for (std::size_t i = 0; i < ext.size(); ++i) {
		char c = tail[i];
		if (c >= 'A' && c <= 'Z') {
			c = static_cast<char>(c - 'A' + 'a');
		}
		if (c != ext[i]) {
			return save_target::kVwxExtension;
		}
	}
	return save_target::kStaExtension;
}

// checkOpenPath は open の path を検証する（形式 → 実在 → 開いている図面と一致しない）。通過すれば
// 真。
bool checkOpenPath(const std::string &path, const std::vector<OpenDocument> &before,
                   const OpenEnvironment &environment, ToolStatus &status) {
	std::string problem;
	if (!environment.form(path, extensionOf(path), problem)) {
		// 形式の規則は save の to と共通で、文言は to を名指すため、open の引数の名前に読み替える。
		// 拡張子は .sta 以外を .vwx として検証するため、.vwx と .sta の両方を示す。
		if (problem.starts_with("to ")) {
			problem.replace(0, 2, "path");
		}
		if (problem.starts_with("path の拡張子が ")) {
			problem = "path の拡張子が .vwx でも .sta でもありません";
		}
		args::fail(status, ErrorCode::InvalidArgs,
		           std::string(kOpenSpec.name) + " の引数が誤っています: " + problem);
		return false;
	}
	// 指定するものが実在しない・ファイルでないことは引数の誤り（共通の規則の 3）。
	save_target::Probe probe = environment.probe(path);
	if (probe.entry == save_target::Entry::Missing) {
		args::fail(status, ErrorCode::InvalidArgs,
		           std::string(kOpenSpec.name) + " の引数が誤っています: " + path +
		               " がありません");
		return false;
	}
	if (probe.entry == save_target::Entry::Directory) {
		args::fail(status, ErrorCode::InvalidArgs,
		           std::string(kOpenSpec.name) + " の引数が誤っています: " + path +
		               " はフォルダです");
		return false;
	}
	if (probe.entry == save_target::Entry::Failed) {
		args::fail(status, ErrorCode::Internal, path + " を確認できませんでした",
		           Json::object({{"reason", Json::string(std::string(kPathCheckFailed))},
		                         {"os_error", Json::integer(probe.osError)}}));
		return false;
	}
	// 開いている図面のファイルを同じ文字列で渡すと OpenDocumentPath は false を返すのみだが、
	// 別の文字列（大文字と小文字・Unicode の正規化の相違・リンク・短い名前など）で渡すと、
	// 確認なしに元のファイルに結び付かないコピーとして開く（Findings「Documents」の
	// 「既に開いているファイルは、もう一度は開けない」・「同じ名前の 2 枚」）。呼び出し元が
	// 気付かずにコピーを編集しないように、save の to_is_open と同じ比較か、ファイルの同一性で
	// 一致すれば拒否し、一致した図面のパスを返す（activate に渡せる）。
	std::optional<save_target::FileId> id;
	bool identified = false;
	for (const OpenDocument &open : before) {
		if (open.path.empty()) {
			continue;
		}
		bool same = environment.same(path, open.path);
		if (!same) {
			if (!identified) {
				id = environment.identify(path);
				identified = true;
			}
			same = id && environment.identify(open.path) == id;
		}
		if (same) {
			args::fail(status, ErrorCode::Internal,
			           path + " は図面 " + open.path +
			               " として既に開いています（activate で前面にしてください）",
			           Json::object({{"reason", Json::string(std::string(kAlreadyOpen))},
			                         {"document", Json::string(open.path)}}));
			return false;
		}
	}
	return true;
}

}

Json openDocument(const Json &args, Documents &docs, const OpenEnvironment &environment,
                  ToolStatus &status) {
	args::Reader reader(args, kOpenSpec.name, status);
	reader.onlyKnown({"path"});
	std::optional<std::string> path = reader.string("path");
	if (!reader.ok()) {
		return Json();
	}
	std::vector<OpenDocument> before = docs.list();
	if (path && !checkOpenPath(*path, before, environment, status)) {
		return Json();
	}
	if (environment.maxDocuments > 0 && before.size() >= environment.maxDocuments) {
		args::fail(
		    status, ErrorCode::Internal,
		    "開いている図面が " + std::to_string(before.size()) +
		        " 枚あるため、開きませんでした（Vectorworks が警告を表示して停止するため）",
		    Json::object(
		        {{"reason", Json::string(std::string(kTooManyDocuments))},
				 {"limit", Json::integer(static_cast<std::int64_t>(environment.maxDocuments))}}));
		return Json();
	}
	bool returned = docs.openPath(path);
	// 戻り値のみを信頼せず（開けない場合も true を返す場面がある。Findings「Documents」の「開いて
	// いられる図面は 8 枚まで」）、開いた後の一覧で、開く前に無かった図面を探索する。
	std::vector<OpenDocument> after = docs.list();
	std::vector<OpenDocument> added;
	std::ranges::copy_if(after, std::back_inserter(added), [&](const OpenDocument &document) {
		return std::ranges::find(before, document.ref, &OpenDocument::ref) == before.end();
	});
	if (added.empty()) {
		args::fail(
		    status, ErrorCode::Internal,
		    (path ? *path + " を開けませんでした" : std::string("新しい図面を開けませんでした")) +
		        "（OpenDocumentPath が " + (returned ? "true" : "false") + " を返した）",
		    Json::object({{"reason", Json::string(std::string(kNotOpened))},
			              {"open_returned", Json::boolean(returned)}}));
		return Json();
	}
	// 開いた図面は前面になる（同じ節の「カレント文書とカレントレイヤは即座に新しい文書へ移る」）。
	// 新しい項目が 2 つ以上あれば、前面のものを返す。
	auto front = std::ranges::find_if(added, &OpenDocument::active);
	const OpenDocument &opened = front != added.end() ? *front : added.front();
	Json result = documentJson(opened);
	result.set("active", Json::boolean(opened.active));
	return result;
}

Json activate(const Json &args, Documents &docs, ToolStatus &status) {
	args::Reader reader(args, kActivateSpec.name, status);
	reader.onlyKnown({"document", "ref"});
	DocumentSpec spec = readDocument(reader);
	const std::string &document = spec.path;
	if (!reader.ok()) {
		return Json();
	}
	std::vector<OpenDocument> before = docs.list();
	if (before.empty()) {
		args::noDocument(status);
		return Json();
	}
	Target target = findTarget(before, spec, kActivateSpec.name, "前面にし", status);
	if (!target.found) {
		return Json();
	}
	Json result = Json::object({{"document", Json::string(document)}});
	if (target.document.active) {
		return result;
	}
	// save の bringForward と同じく、SwitchToOpenFile の戻り値のみを信頼せず、切り替えた後の一覧で
	// 確認する。前面は戻さない（前面にすることがこのツールの目的であるため）。
	bool switched = docs.switchTo(target.document.ref);
	std::vector<OpenDocument> after = docs.list();
	bool front = switched && std::ranges::any_of(after, [&](const OpenDocument &open) {
		             return open.active && open.ref == target.document.ref &&
					        open.path == target.document.path;
	             });
	if (!front) {
		args::fail(status, ErrorCode::Internal,
		           "図面 " + documentLabel(target.document) +
		               " を前面にできませんでした（SwitchToOpenFile）");
		return Json();
	}
	return result;
}

bool inFront(Documents &docs, const DocumentSpec &document, std::string_view tool,
             std::string_view undone, ToolStatus &status, const std::function<void()> &operate) {
	std::vector<OpenDocument> before = docs.list();
	if (before.empty()) {
		args::noDocument(status);
		return false;
	}
	Target target = findTarget(before, document, tool, undone, status);
	if (!target.found) {
		return false;
	}
	// ここから抜けるまで、いずれの経路でも前面を戻す（save と同じ）。
	FrontGuard guard(docs, target);
	if (!bringForward(docs, target, guard, status)) {
		return false;
	}
	operate();
	guard.restore(docs.list());
	return true;
}

Json exportPdf(const Json &args, Documents &docs, SheetPdf &pdf, const SaveEnvironment &environment,
               ToolStatus &status) {
	// 1. 引数の形式（to の形式を含む）。
	args::Reader reader(args, kExportPdfSpec.name, status);
	reader.onlyKnown({"document", "ref", "sheets", "to"});
	DocumentSpec spec = readDocument(reader);
	const std::string &document = spec.path;
	std::vector<std::string> sheets = reader.requiredStrings("sheets");
	std::string to = reader.requiredString("to");
	if (!reader.ok()) {
		return Json();
	}
	std::string problem;
	std::optional<std::string> checked = environment.form(to, save_target::kPdfExtension, problem);
	if (!checked) {
		args::fail(status, ErrorCode::InvalidArgs,
		           std::string(kExportPdfSpec.name) + " の引数が誤っています: " + problem);
		return Json();
	}
	// 2. 図面が存在しない。
	std::vector<OpenDocument> before = docs.list();
	if (before.empty()) {
		args::noDocument(status);
		return Json();
	}
	// 3. 指定する図面。シートレイヤは前面の図面からのみ読み取れ、前面でない図面のシートは書き出せ
	// ないため、前面にしてから検証する（Findings「PDF Export」）。
	Target target = findTarget(before, spec, kExportPdfSpec.name, "書き出し", status);
	if (!target.found) {
		return Json();
	}
	// ここから抜けるまで、いずれの経路でも前面を戻す（書き出しの途中で例外を送出した・一覧を読み取れずに
	// 例外を送出した場合も。送出した例外は Server が internal で応答する）。
	FrontGuard guard(docs, target);
	if (!bringForward(docs, target, guard, status)) {
		return Json();
	}
	Json result = exportFront(document, sheets, to, *checked, pdf, environment, status);
	// 成否に関わらず前面を戻す。
	guard.restore(docs.list());
	return result;
}

}
