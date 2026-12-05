#include "core/DocumentTools.h"

#include "core/Args.h"
#include "core/Files.h"

#include <algorithm>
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

// findTarget は document に完全に一致する図面を 1 つ探索する。存在しなければ invalid_args、
// 2 枚以上ならば internal（document_ambiguous）で失敗する。undone は失敗の文言の動詞（「保存し」
// 「閉じ」）。パスを読み取れなかった図面（path が空）は指定できないため、一致の対象から除外する
// （空の document でその図面を閉じられないように）。
Target findTarget(const std::vector<OpenDocument> &list, const std::string &document,
                  std::string_view tool, std::string_view undone, ToolStatus &status) {
	Target target;
	std::optional<std::size_t> at = args::findOne(
	    list, [&](const OpenDocument &open) { return !open.path.empty() && open.path == document; },
	    tool,
	    [&] {
		    return "開いている図面に " + document +
			       " がありません（documents の path を渡してください）";
	    },
	    kDocumentAmbiguous,
	    [&](int matches) {
		    return "パスが " + document + " の図面が " + std::to_string(matches) +
			       " 枚あるので、どれも" + std::string(undone) + "ませんでした";
	    },
	    status);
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
	           "図面 " + target.document.path + " を前面にできませんでした（SwitchToOpenFile）");
	return false;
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
	                     {"untitled", Json::boolean(open.untitled)}});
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
	reader.onlyKnown({"document", "to"});
	std::string document = reader.requiredString("document");
	std::string to = reader.requiredString("to");
	if (!reader.ok()) {
		return Json();
	}
	std::string problem;
	std::optional<std::string> checked = environment.form(to, problem);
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
	Target target = findTarget(before, document, kSaveSpec.name, "保存し", status);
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
		           "保存しましたが、保存したあとの前面の図面を一覧から読めませんでした");
		return Json();
	}
	return Json::object({{"document", Json::string(document)}, {"path", Json::string(path)}});
}

Json close(const Json &args, Documents &docs, ToolStatus &status) {
	args::Reader reader(args, kCloseSpec.name, status);
	reader.onlyKnown({"document"});
	std::string document = reader.requiredString("document");
	if (!reader.ok()) {
		return Json();
	}
	std::vector<OpenDocument> before = docs.list();
	if (before.empty()) {
		args::noDocument(status);
		return Json();
	}
	Target target = findTarget(before, document, kCloseSpec.name, "閉じ", status);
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
	if (std::ranges::find(after, document, &OpenDocument::path) != after.end()) {
		args::failWithReason(status, kNotClosed, "図面 " + document + " が閉じませんでした");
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

bool inFront(Documents &docs, const std::string &document, std::string_view tool,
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

}
