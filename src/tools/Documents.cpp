#include "PluginPrefix.h"

#include "Interfaces/VectorWorks/Filing/IExportPDF.h"

#include "core/DocumentTools.h"
#include "core/PathCompare.h"
#include "core/Quit.h"
#include "core/ReadTools.h"
#include "core/SaveTarget.h"
#include "tools/Script.h"
#include "tools/Text.h"
#include "tools/Tools.h"

#include <cstddef>
#include <cstdint>
#include <optional>
#include <stdexcept>
#include <string>
#include <vector>

// 図面を操作するツール（documents・open・activate・save・close・export_pdf）の SDK の側。
// SDK の呼び出しを core::Documents・core::SheetPdf として渡すのみで、検証の順序・
// 保存先の検証・前面を戻す手順・結果の形式は src/core/DocumentTools.cpp
// （docs/plugin/tools.md「図面を操作するツール」・「export_pdf」。Findings「Documents」の
// 「指定した図面を保存する・閉じる」・Findings「PDF Export」）。

namespace VwCli::tools {

namespace {

// pathOf は図面のパス。SDK が返す文字列をそのまま返す（正規化しない。docs/plugin/tools.md
// 「documents」）。読み取れなければ空。
std::string pathOf(const VectorWorks::Filing::IFileIdentifierPtr &file) {
	if (!file) {
		return {};
	}
	TXString path;
	if (file->GetFileFullPath(path) != kVCOMError_NoError) {
		return {};
	}
	return utf8(path);
}

// kMaxDocuments は open が検証する開いていられる図面の数（0 は検証しない）。Windows のみ 8 枚で、
// mac の上限は計測されていない（Findings「Documents」の「開いていられる図面は 8 枚まで」）。
#ifdef _WIN32
constexpr std::size_t kMaxDocuments = core::kWindowsMaxDocuments;
#else
constexpr std::size_t kMaxDocuments = 0;
#endif

class SdkDocuments final : public core::Documents {
public:
	std::vector<core::OpenDocument> list() override {
		VectorWorks::TVWArray_OpenFileInformation files;
		gSDK->GetOpenFilesList(files);
		std::vector<core::OpenDocument> out;
		for (std::size_t i = 0; i < files.GetSize(); ++i) {
			const VectorWorks::SOpenFileInformation &info = files.GetAt(i);
			out.push_back(core::OpenDocument{pathOf(info.fpFileID), info.fIsInMemoryOnly,
			                                 info.fIsActive,
			                                 static_cast<std::int32_t>(info.fFileRef)});
		}
		return out;
	}

	bool switchTo(std::int32_t ref) override { return gSDK->SwitchToOpenFile(ref); }

	std::uint32_t saveActive(const std::string &path) override {
		// プラグインはパスを書き換えずに渡す（形式は core が事前に検証している）。
		VectorWorks::Filing::IFileIdentifierPtr file(VectorWorks::Filing::IID_FileIdentifier);
		if (!file || file->Set(TXString(path)) != kVCOMError_NoError) {
			throw std::runtime_error("保存先の IFileIdentifier を作成できませんでした");
		}
		return static_cast<std::uint32_t>(gSDK->SaveActiveDocumentPath(file));
	}

	// CloseDocument は保存の確認を表示せずに閉じ、未保存の変更を破棄する。閉じても false を
	// 返すことがあるため、成否は core が閉じた後の一覧で判定する（Findings
	// 「CloseDocument() は false を返しながら閉じている」）。
	void closeActive() override { (void)gSDK->CloseDocument(); }

	// OpenDocumentPath はエラーのダイアログを表示しない指定（false）で呼び出す。
	// 開いたか否かは core が開いた後の一覧で判定する（Findings「Documents」）。
	// path が空ならば nullptr を渡し、空の無題の図面を開く
	// （同「空の新規文書は OpenDocumentPath(nullptr, false)」）。
	bool openPath(const std::optional<std::string> &path) override {
		if (!path) {
			return gSDK->OpenDocumentPath(nullptr, false);
		}
		VectorWorks::Filing::IFileIdentifierPtr file(VectorWorks::Filing::IID_FileIdentifier);
		if (!file || file->Set(TXString(*path)) != kVCOMError_NoError) {
			throw std::runtime_error("開く図面の IFileIdentifier を作成できませんでした");
		}
		return gSDK->OpenDocumentPath(file, false);
	}

	// 一覧が空でも、CloseDocument で閉じた図面が内部に残存していれば真を返す（core の
	// clearClosedDocuments が使用する。Findings「Documents」の
	// 「閉じた図面が残り、終了で保存の確認が出る」）。パスは使用しない。
	bool hasActive() override {
		VectorWorks::Filing::IFileIdentifierPtr file(VectorWorks::Filing::IID_FileIdentifier);
		bool saved = false;
		return gSDK->GetActiveDocument(&file, saved);
	}
};

// SdkSheetPdf は IExportPDF で前面の図面のシートを書き出す（Findings「PDF Export」の「呼び方」）。
// ダイアログは表示しない。書き出しは自身の undo イベントで囲んで破棄し、取り消しの
// 履歴に段を残さない（Findings「PDF Export」の「段を残さずに書き出す」）。
class SdkSheetPdf final : public core::SheetPdf {
public:
	SdkSheetPdf() = default;
	SdkSheetPdf(const SdkSheetPdf &) = delete;
	SdkSheetPdf &operator=(const SdkSheetPdf &) = delete;
	// open と close は、例外を送出する場合も、送出する前に undo イベントを閉じて利用者の設定を戻す
	// （破棄する時点では FrontGuard が前面の図面を戻しており、他の図面に作用するため）。
	// 破棄する際は、設定を変更したまま戻していない場合のみ戻す（fOpenInViewer と範囲の変更が
	// 残らないように）。
	~SdkSheetPdf() override {
		if (!changed_) {
			return;
		}
		try {
			restore();
		} catch (...) {
			// 破棄する際は例外を送出しない（例外の経路で破棄されると
			// std::terminate になるため。FrontGuard と同じ）。
			return;
		}
	}

	// 開いているかは図面ごとであるため、前面にした後に呼び出す（core が呼び出す順序）。
	bool undoEventOpen() override { return gSDK->IsCurrentlyBuildingAnUndoEvent(); }

	std::vector<Layer> layers() override {
		std::vector<Layer> layers;
		// レイヤの列挙は読み取りツールと同じ（GetDrawingHeader の子の内、型が kLayerNode のもの。
		// Findings「Layers and Stories」の「レイヤを列挙する」）。
		for (MCObjectHandle layer = gSDK->FirstMemberObj(gSDK->GetDrawingHeader());
		     layer != nullptr; layer = gSDK->NextObject(layer)) {
			if (gSDK->GetObjectTypeN(layer) != ::kLayerNode) {
				continue;
			}
			TVariableBlock value;
			Sint16 type = 0;
			bool sheet = gSDK->GetObjectVariable(layer, ovLayerType, value) &&
			             value.GetSint16(type) && type == core::kLayerSheet;
			TXString name;
			gSDK->GetObjectName(layer, name);
			layers.push_back({utf8(name), sheet});
		}
		return layers;
	}

	std::uint32_t open(const std::string &path) override {
		// IExportPDF は書き出す図面を前面にした後に作る（Findings「PDF Export」の「呼び方」の順序。
		// 作った時点の前面の図面に依るかは確認していないため）。
		pdf_.emplace(VectorWorks::Filing::IID_ExportPDF);
		if (!*pdf_ || (*pdf_)->GetOptions(saved_) != kVCOMError_NoError) {
			throw std::runtime_error("IExportPDF を作れませんでした");
		}
		// fOpenInViewer の既定値は起動ごとに変化するため、毎回偽にする（書き出す度に PDF を開く
		// アプリケーションが前面に表示されないように）。範囲は、シートを用紙の大きさの 1 頁にする
		// eWholeAreaAsOnePage とする（eCurrentView は画面の大きさの頁になる）。他は利用者の設定の
		// まま（Findings「PDF Export」の「設定」）。
		VectorWorks::Filing::SExportPDFOptions options = saved_;
		options.fOpenInViewer = false;
		options.fExportRangeKind = VectorWorks::Filing::SExportPDFOptions::eWholeAreaAsOnePage;
		// 書き出しは現在のレイヤを書き出したシートに変える（Windows の
		// VW 2025）ため、書き出す前の現在のレイヤを覚え、finish で戻す
		// （Findings「PDF Export」の「Windows（VW 2025）での違い」。現在の
		// レイヤがシートのまま前面の図面を切り替えると、Vectorworks ごと
		// 落ちた）。
		layer_ = gSDK->GetCurrentLayer();
		// SetOptions を呼び出す前に記録する（SetOptions が例外を送出した場合も戻す）。
		changed_ = true;
		bool undoOpened = false;
		std::uint32_t error = 0;
		try {
			if ((*pdf_)->SetOptions(options) != kVCOMError_NoError) {
				throw std::runtime_error("PDF の書き出しの設定を変更できませんでした");
			}
			VectorWorks::Filing::IFileIdentifierPtr file(VectorWorks::Filing::IID_FileIdentifier);
			if (!file || file->Set(TXString(path)) != kVCOMError_NoError) {
				throw std::runtime_error("書き出す先の IFileIdentifier を作れませんでした");
			}
			// ExportPDFPages は現在のレイヤと異なるシートごとに「画面移動」の段を積むため、
			// 自身のイベントで囲み、close で破棄する（Findings「PDF Export」の
			// 「段を残さずに書き出す」）。名前は破棄するため表示されない。
			gSDK->SetUndoMethod(kUndoSwapObjects);
			undoOpened = true;
			gSDK->NameUndoEvent("Export PDF");
			error = static_cast<std::uint32_t>((*pdf_)->OpenPDFDocument(file));
		} catch (...) {
			// 書き出す図面が前面にある間に閉じて戻す（破棄する時点では
			// FrontGuard が前面を戻している）。
			if (undoOpened) {
				removeUndoQuietly();
			}
			restoreQuietly();
			throw;
		}
		if (error != 0) {
			finish();
		}
		return error;
	}

	std::uint32_t page(const std::string &sheet) override {
		return static_cast<std::uint32_t>((*pdf_)->ExportPDFPages(TXString(sheet)));
	}

	// ClosePDFDocument から戻った時点で書き込みは完了している（Findings「PDF Export」の結論）。
	std::uint32_t close() override {
		std::uint32_t error = 0;
		try {
			error = static_cast<std::uint32_t>((*pdf_)->ClosePDFDocument());
		} catch (...) {
			// 書き出す図面が前面にある間に閉じて戻す（破棄する時点では
			// FrontGuard が前面を戻している）。
			removeUndoQuietly();
			restoreQuietly();
			throw;
		}
		finish();
		return error;
	}

private:
	// finish は open で開いた undo イベントを閉じ、設定を戻す。undo イベントを閉じる処理が例外を
	// 送出しても、書き出す図面が前面にある間に設定を戻してから送出する。
	void finish() {
		try {
			restoreLayerQuietly();
			removeUndo();
		} catch (...) {
			restoreQuietly();
			throw;
		}
		restore();
	}

	// restoreLayer は書き出す前の現在のレイヤに戻す（変わっていなければ
	// 何もしない）。undo イベントを閉じる前に呼び出し、戻す操作も同じ
	// イベントごと破棄する。
	void restoreLayer() {
		if (layer_ != nullptr && gSDK->GetCurrentLayer() != layer_) {
			gSDK->SetCurrentLayer(layer_);
		}
	}

	// restoreLayerQuietly は現在のレイヤを戻す。戻せなくても undo イベントは閉じるため、戻す処理の
	// 例外は破棄する（イベントが開いたまま残ると、利用者の以後の操作がそのイベントに入る）。
	void restoreLayerQuietly() {
		try {
			restoreLayer();
		} catch (...) {
			return;
		}
	}

	// removeUndo は open で開いた undo イベントを、取り消しの履歴に残さずに閉じる。
	static void removeUndo() { (void)gSDK->EndAndRemoveUndoEvent(); }

	// removeUndoQuietly は例外を送出している途中で undo イベントを閉じる。閉じる処理の例外は、
	// 抜ける理由の例外を差し替えないように破棄する（FrontGuard と同じ）。
	void removeUndoQuietly() {
		restoreLayerQuietly();
		try {
			removeUndo();
		} catch (...) {
			return;
		}
	}

	// restore は退避した利用者の設定を戻す（fOpenInViewer は保存される設定であるため）。1 度のみ
	// 戻す（破棄する際に戻し直さない）。戻せなければ例外で internal にする（設定が変わったまま
	// 成功を返さないように）。
	void restore() {
		changed_ = false;
		VCOMError error = (*pdf_)->SetOptions(saved_);
		if (error != kVCOMError_NoError) {
			std::string code = std::to_string(static_cast<std::uint32_t>(error));
			throw std::runtime_error("PDF の書き出しの設定を元に戻せませんでした（SetOptions が " +
			                         code + " を返した）");
		}
	}

	// restoreQuietly は例外を送出している途中で設定を戻す。戻す処理の例外は、抜ける理由の例外を
	// 差し替えないように破棄する（FrontGuard と同じ）。
	void restoreQuietly() {
		try {
			restore();
		} catch (...) {
			return;
		}
	}

	// open の時点の現在のレイヤ（finish で戻す）。
	MCObjectHandle layer_ = nullptr;
	// open で作る（page・close・restore は open が作った後にのみ呼び出される）。
	std::optional<VectorWorks::Filing::IExportPDFPtr> pdf_;
	VectorWorks::Filing::SExportPDFOptions saved_;
	// open で設定を変更し、まだ戻していないか。
	bool changed_ = false;
};

}

core::Json documents(const core::Json &args, const core::ToolContext & /*context*/,
                     core::ToolStatus &status) {
	SdkDocuments docs;
	return core::documents(args, docs, status);
}

core::Json save(const core::Json &args, const core::ToolContext & /*context*/,
                core::ToolStatus &status) {
	SdkDocuments docs;
	// プラグインの OS の to の形式の規則と、実際の比較方法・ファイルシステムに問い合わせる関数を
	// 渡す（CI では検証できないため、実機の確認で、大文字と小文字のみが異なる to が
	// to_is_open になることを確認する）。
	core::SaveEnvironment environment{core::save_target::kNativeForm,
	                                  {&core::path_compare::equivalent, &core::save_target::probeTo,
	                                   &core::save_target::probeParent}};
	return core::save(args, docs, environment, status);
}

core::Json close(const core::Json &args, const core::ToolContext & /*context*/,
                 core::ToolStatus &status) {
	SdkDocuments docs;
	return core::close(args, docs, status);
}

core::Json openDocument(const core::Json &args, const core::ToolContext & /*context*/,
                        core::ToolStatus &status) {
	SdkDocuments docs;
	// path の検証は save の to と同じ規則・比較を使用する（拡張子は core が .vwx か .sta にする）。
	// 問い合わせはリンクをたどる（開くのはリンクの参照先であるため）。
	core::OpenEnvironment environment{
	    core::save_target::kNativeForm, &core::path_compare::equivalent,
	    &core::save_target::probeParent, &core::save_target::identify, kMaxDocuments};
	return core::openDocument(args, docs, environment, status);
}

core::Json activate(const core::Json &args, const core::ToolContext & /*context*/,
                    core::ToolStatus &status) {
	SdkDocuments docs;
	return core::activate(args, docs, status);
}

// run_script は図面を前面にする手順を図面を操作するツールと共有するため、同じ SdkDocuments を渡す
// （Python のエンジンと undo の記録は Script.cpp）。
core::Json runScript(const core::Json &args, const core::ToolContext & /*context*/,
                     core::ToolStatus &status) {
	SdkDocuments docs;
	return runScriptIn(args, docs, status);
}

core::Json generalNotes(const core::Json &args, const core::ToolContext & /*context*/,
                        core::ToolStatus &status) {
	SdkDocuments docs;
	return generalNotesIn(args, docs, status);
}

core::Json setGeneralNotes(const core::Json &args, const core::ToolContext & /*context*/,
                           core::ToolStatus &status) {
	SdkDocuments docs;
	return setGeneralNotesIn(args, docs, status);
}

core::Json exportPdf(const core::Json &args, const core::ToolContext & /*context*/,
                     core::ToolStatus &status) {
	SdkDocuments docs;
	SdkSheetPdf pdf;
	// 書き出す先の検証は save と同じ関数を渡す（形式の拡張子は core が .pdf にする）。
	core::SaveEnvironment environment{core::save_target::kNativeForm,
	                                  {&core::path_compare::equivalent, &core::save_target::probeTo,
	                                   &core::save_target::probeParent}};
	return core::exportPdf(args, docs, pdf, environment, status);
}

// quit は開いている図面の一覧（GetOpenFilesList）のみを読み取るため、図面を操作するツールと
// 同じインターフェースを使用する。
// 終了は依頼しない（終了の依頼を返すのみで、依頼するのは受付処理の外の Clock）。
core::Json quit(const core::Json &args, const core::ToolContext &context,
                core::ToolStatus &status) {
	SdkDocuments docs;
	return core::quit(args, context, docs, status);
}

}
