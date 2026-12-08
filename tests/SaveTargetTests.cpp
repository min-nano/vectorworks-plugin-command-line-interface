#include "TestSupport.h"

#include "core/Json.h"
#include "core/SaveTarget.h"

#include <cerrno>
#include <filesystem>
#include <fstream>
#include <optional>
#include <string>
#include <string_view>
#include <vector>

#ifdef _WIN32
#include "core/WindowsPath.h"

#ifndef NOMINMAX
#define NOMINMAX
#endif
#ifndef WIN32_LEAN_AND_MEAN
#define WIN32_LEAN_AND_MEAN
#endif
#include <windows.h>

#include <cstdlib>
#endif

// save の保存先の検証（docs/plugin/save-target.md）。to の形式の規則は mac と
// Windows の両方を、全ての OS で明示的に指定して呼び出す。ファイルシステムに問い合わせる関数は、
// この OS の本物を呼び出す。

namespace save_target = VwCli::core::save_target;
using save_target::Entry;
using save_target::Probe;
using VwCli::core::ErrorCode;
using VwCli::core::Json;
using VwCli::core::ToolStatus;
using VwCli::test::must;
using VwCli::test::reasonOf;
using VwCli::test::TempDir;
using VwCli::test::utf8;

namespace {

std::optional<std::string> mac(std::string_view to) {
	std::string problem;
	std::optional<std::string> parent =
	    save_target::checkMacTo(to, save_target::kVwxExtension, problem);
	CHECK(parent.has_value() == problem.empty());
	return parent;
}

std::optional<std::string> windows(std::string_view to) {
	std::string problem;
	std::optional<std::string> parent =
	    save_target::checkWindowsTo(to, save_target::kVwxExtension, problem);
	CHECK(parent.has_value() == problem.empty());
	return parent;
}

void macParent(std::string_view to, std::string_view parent) {
	std::optional<std::string> got = mac(to);
	CHECK_EQ(got.value_or("<refused>"), std::string(parent));
}

void windowsParent(std::string_view to, std::string_view parent) {
	std::optional<std::string> got = windows(to);
	CHECK_EQ(got.value_or("<refused>"), std::string(parent));
}

std::string repeat(std::string_view text, std::size_t times) {
	std::string out;
	for (std::size_t i = 0; i < times; ++i) {
		out += text;
	}
	return out;
}

}

TEST(MacToAcceptsAbsolutePaths) {
	macParent("/Users/me/tmp/a.vwx", "/Users/me/tmp");
	macParent("/Users/me/tmp/A.VWX", "/Users/me/tmp");
	macParent("/Users/me/図面 1.Vwx", "/Users/me");
	// ルートの直下の親はルート。
	macParent("/a.vwx", "/");
	// mac では \ も : もファイル名の文字。
	macParent("/x/a\\b:c.vwx", "/x");
	macParent("/x/" + repeat("a", 251) + ".vwx", "/x");
}

TEST(MacToRejectsBadForms) {
	for (std::string to : {
	         std::string(""),
	         std::string("a.vwx"),
	         std::string("./a.vwx"),
	         std::string("~/a.vwx"),
	         std::string("C:\\x\\a.vwx"),
	         std::string("//a.vwx"),
	         std::string("/x//a.vwx"),
	         std::string("/x/./a.vwx"),
	         std::string("/x/../a.vwx"),
	         std::string("/x/."),
	         std::string("/x/a.vwx/"),
	         std::string("/x/"),
	         std::string("/"),
	         std::string("/x/a.txt"),
	         std::string("/x/a.dwg"),
	         std::string("/x/a.vwx."),
	         std::string("/x/a.vw"),
	         std::string("/x/vwx"),
	         std::string("/x/a"),
	         std::string("/x/a\tb.vwx"),
	         std::string("/x/a\nb.vwx"),
	         std::string("/x/a\x1f.vwx"),
	         std::string("/x/a\0b.vwx", 10),
	         // 255 バイトを超える段と、1024 バイト以上（mac は UTF-8 のバイトで計数する）。
	         "/x/" + repeat("a", 252) + ".vwx",
	         "/x/" + repeat("あ", 84) + ".vwx",
	     }) {
		CHECK(!mac(to));
	}
	// 全体は 1023 バイトまで受理し、1024 バイト以上を拒否する（段はいずれも 255 バイト以下）。
	std::string base = "/" + repeat(repeat("a", 200) + "/", 4);
	std::string fits = base + repeat("b", 1023 - base.size() - 4) + ".vwx";
	CHECK_EQ(fits.size(), std::size_t{1023});
	CHECK(mac(fits));
	CHECK(!mac(base + repeat("b", 1024 - base.size() - 4) + ".vwx"));
}

TEST(WindowsToAcceptsDrivePathsAndUnc) {
	windowsParent("C:\\Users\\me\\a.vwx", "C:\\Users\\me");
	windowsParent("d:\\x\\A.VWX", "d:\\x");
	// ルートの直下の親はルート（区切りを含む）。
	windowsParent("C:\\a.vwx", "C:\\");
	windowsParent("\\\\server\\share\\a.vwx", "\\\\server\\share\\");
	windowsParent("\\\\server\\share\\x\\a.vwx", "\\\\server\\share\\x");
	windowsParent("\\\\localhost\\共有\\図面.vwx", "\\\\localhost\\共有\\");
	// 予約された名前は拒否しない（SDK が通常通り保存した）。
	windowsParent("C:\\x\\CON.vwx", "C:\\x");
	// 段の途中の . と空白は差し支えない（末尾のみを確認する）。
	windowsParent("C:\\x.y\\a b\\a.vwx", "C:\\x.y\\a b");
	windowsParent("C:\\" + repeat("a", 251) + ".vwx", "C:\\");
}

TEST(WindowsToRejectsBadForms) {
	for (std::string to : {
	         std::string(""),
	         std::string("a.vwx"),
	         std::string("x\\a.vwx"),
	         // / を含む（修正して渡さない）。
	         std::string("C:/x/a.vwx"),
	         std::string("C:\\x/a.vwx"),
	         std::string("//server/share/a.vwx"),
	         std::string("/a.vwx"),
	         // \\?\・\\.\・ドライブ相対・ルート相対。
	         std::string("\\\\?\\C:\\x\\a.vwx"),
	         std::string("\\\\?\\UNC\\server\\share\\a.vwx"),
	         std::string("\\\\.\\C:\\x\\a.vwx"),
	         std::string("C:a.vwx"),
	         std::string("\\a.vwx"),
	         std::string("1:\\a.vwx"),
	         // サーバーか共有かファイル名の無い UNC と、先頭の区切りが 3 つ以上。
	         std::string("\\\\server\\a.vwx"),
	         std::string("\\\\server\\share"),
	         std::string("\\\\server\\share\\"),
	         std::string("\\\\\\server\\share\\a.vwx"),
	         std::string("\\\\"),
	         // . と .. と空の段。
	         std::string("C:\\x\\.\\a.vwx"),
	         std::string("C:\\x\\..\\a.vwx"),
	         std::string("C:\\x\\\\a.vwx"),
	         std::string("C:\\"),
	         std::string("C:\\x\\"),
	         // 途中の段の末尾が . か空白（UNC のサーバーと共有の段も）。
	         std::string("C:\\x.\\a.vwx"),
	         std::string("C:\\x..\\a.vwx"),
	         std::string("C:\\x \\a.vwx"),
	         std::string("\\\\fs.example.\\share\\a.vwx"),
	         std::string("\\\\server \\share\\a.vwx"),
	         std::string("\\\\server\\share.\\a.vwx"),
	         // 拡張子と末尾の . か空白。
	         std::string("C:\\x\\a.txt"),
	         std::string("C:\\x\\a"),
	         std::string("C:\\x\\a.vwx."),
	         std::string("C:\\x\\a.vwx "),
	         // 使用できない文字（UNC のサーバーと共有の段も）。
	         std::string("C:\\x\\a<b.vwx"),
	         std::string("C:\\x\\a>b.vwx"),
	         std::string("C:\\x\\a:b.vwx"),
	         std::string("C:\\x\\a\"b.vwx"),
	         std::string("C:\\x\\a|b.vwx"),
	         std::string("C:\\x\\a?b.vwx"),
	         std::string("C:\\x\\a*b.vwx"),
	         std::string("\\\\ser:ver\\share\\a.vwx"),
	         std::string("\\\\server\\sh*re\\a.vwx"),
	         // 制御文字。
	         std::string("C:\\x\\a\tb.vwx"),
	         std::string("C:\\x\\a\0b.vwx", 12),
	         // 255 文字を超える段（UTF-16 の単位。サロゲートペアは 2 つ）。
	         "C:\\" + repeat("a", 252) + ".vwx",
	         "C:\\" + repeat("\xF0\x9F\x98\x80", 126) + ".vwx",
	     }) {
		CHECK(!windows(to));
	}
	// 段は 255 文字（UTF-16 の単位）まで受理する。日本語の 1 文字は UTF-8 で 3 バイトでも 1 つと
	// 数える。
	CHECK(windows("C:\\" + repeat("あ", 251) + ".vwx"));
	CHECK(windows("C:\\" + repeat("\xF0\x9F\x98\x80", 125) + "a.vwx"));
}

// 全体が 260 文字（UTF-16 の単位）以上なら拒否し、259 文字までは受理する。
TEST(WindowsToRejectsMaxPath) {
	std::string base = "C:\\" + repeat("abcdefghi\\", 24);
	std::string fits = base + repeat("a", 259 - base.size() - 4) + ".vwx";
	CHECK_EQ(fits.size(), std::size_t{259});
	CHECK(windows(fits));
	CHECK(!windows(base + repeat("a", 260 - base.size() - 4) + ".vwx"));
	// サロゲートペアは 2 つと数える（バイトでも文字でもない）。
	std::string surrogates =
	    base + repeat("\xF0\x9F\x98\x80", (259 - base.size() - 4) / 2) + ".vwx";
	CHECK(windows(surrogates));
	CHECK(!windows(surrogates.substr(0, surrogates.size() - 4) + "a.vwx"));
}

// 拡張子は呼び出し元が渡す（save は .vwx、export_pdf は .pdf）。他の規則は拡張子に依らない。
TEST(ToExtensionIsGivenByTheTool) {
	auto check = [](save_target::FormCheck form, std::string_view to, std::string_view extension) {
		std::string problem;
		std::optional<std::string> parent = form(to, extension, problem);
		CHECK(parent.has_value() == problem.empty());
		return parent;
	};
	CHECK_EQ(check(&save_target::checkMacTo, "/x/a.pdf", save_target::kPdfExtension).value_or(""),
	         std::string("/x"));
	CHECK(check(&save_target::checkMacTo, "/x/A.PDF", save_target::kPdfExtension));
	CHECK(!check(&save_target::checkMacTo, "/x/a.vwx", save_target::kPdfExtension));
	CHECK(!check(&save_target::checkMacTo, "/x/a.pdf", save_target::kVwxExtension));
	CHECK(!check(&save_target::checkMacTo, "/x/./a.pdf", save_target::kPdfExtension));
	CHECK_EQ(check(&save_target::checkWindowsTo, "C:\\x\\a.Pdf", save_target::kPdfExtension)
	             .value_or(""),
	         std::string("C:\\x"));
	CHECK(!check(&save_target::checkWindowsTo, "C:\\x\\a.vwx", save_target::kPdfExtension));
	CHECK(!check(&save_target::checkWindowsTo, "C:/x/a.pdf", save_target::kPdfExtension));
	std::string problem;
	CHECK(!save_target::checkMacTo("/x/a.vwx", save_target::kPdfExtension, problem));
	CHECK_EQ(problem, std::string("to の拡張子が .pdf ではありません"));
}

// プラグインが使用する規則は OS のビルドで決定される。
TEST(NativeFormFollowsTheBuild) {
#ifdef _WIN32
	CHECK(save_target::kNativeForm == &save_target::checkWindowsTo);
#else
	CHECK(save_target::kNativeForm == &save_target::checkMacTo);
#endif
}

namespace {

// Recorder は差し替えの比較の方法と問い合わせる関数。呼び出された順を記録する。
struct Recorder {
	std::vector<std::string> calls;
	Probe to{Entry::Missing, 0};
	Probe parent{Entry::Directory, 0};

	save_target::Checks checks() {
		return save_target::Checks{[this](std::string_view open, std::string_view target) {
			                           calls.push_back("same " + std::string(open));
			                           // 差し替えの比較の方法: 大文字と小文字のみを畳む（ASCII）。
			                           if (open.size() != target.size()) {
				                           return false;
			                           }
			                           for (std::size_t i = 0; i < open.size(); ++i) {
				                           auto lower = [](char c) {
					                           return c >= 'A' && c <= 'Z'
					                                      ? static_cast<char>(c - 'A' + 'a')
														  : c;
				                           };
				                           if (lower(open[i]) != lower(target[i])) {
					                           return false;
				                           }
			                           }
			                           return true;
		                           },
		                           [this](const std::string &path) {
			                           calls.push_back("to " + path);
			                           return to;
		                           },
		                           [this](const std::string &path) {
			                           calls.push_back("parent " + path);
			                           return parent;
		                           }};
	}
};

bool runCheck(Recorder &recorder, ToolStatus &status,
              std::vector<std::string> open = {"/u/plan.vwx", "/Applications/VW/名称未設定 1"}) {
	return save_target::check("/u/tmp/a.vwx", "/u/tmp", open, recorder.checks(), status);
}

}

TEST(SaveCheckPassesWhenTheTargetIsNew) {
	Recorder recorder;
	ToolStatus status;
	CHECK(runCheck(recorder, status));
	CHECK(status.code == ErrorCode::None);
	std::vector<std::string> expected = {"same /u/plan.vwx", "same /Applications/VW/名称未設定 1",
	                                     "to /u/tmp/a.vwx", "parent /u/tmp"};
	CHECK(recorder.calls == expected);
}

// 開いている図面と一致する to は、ファイルシステムに問い合わせる前に to_is_open（親が無くても）。
TEST(SaveCheckFindsAnOpenDocumentFirst) {
	Recorder recorder;
	recorder.to = {Entry::Failed, 53};
	recorder.parent = {Entry::Missing, 0};
	ToolStatus status;
	CHECK(!runCheck(recorder, status, {"/U/TMP/A.vwx"}));
	CHECK(status.code == ErrorCode::Internal);
	CHECK_EQ(status.detail, must(R"({"reason":"to_is_open"})"));
	std::vector<std::string> expected = {"same /U/TMP/A.vwx"};
	CHECK(recorder.calls == expected);
}

TEST(SaveCheckRefusesAnExistingTarget) {
	for (Entry entry : {Entry::File, Entry::Directory}) {
		Recorder recorder;
		recorder.to = {entry, 0};
		ToolStatus status;
		CHECK(!runCheck(recorder, status));
		CHECK_EQ(reasonOf(status), std::string("file_exists"));
		// 親は問い合わせない。
		CHECK_EQ(recorder.calls.back(), std::string("to /u/tmp/a.vwx"));
	}
}

TEST(SaveCheckRefusesAMissingParent) {
	for (Entry entry : {Entry::File, Entry::Missing}) {
		Recorder recorder;
		recorder.parent = {entry, 0};
		ToolStatus status;
		CHECK(!runCheck(recorder, status));
		CHECK(status.code == ErrorCode::Internal);
		CHECK_EQ(status.detail, must(R"({"reason":"parent_missing"})"));
	}
}

// OS の呼び出しが「無い」以外の理由で失敗したら、その段階で to_check_failed（番号を整数で載せる）。
TEST(SaveCheckReportsFailedChecks) {
	Recorder recorder;
	recorder.to = {Entry::Failed, 53};
	ToolStatus status;
	CHECK(!runCheck(recorder, status));
	CHECK_EQ(status.detail, must(R"({"reason":"to_check_failed","check":"to","os_error":53})"));
	CHECK_EQ(recorder.calls.back(), std::string("to /u/tmp/a.vwx"));

	Recorder parent;
	parent.parent = {Entry::Failed, 64};
	ToolStatus parentStatus;
	CHECK(!runCheck(parent, parentStatus));
	CHECK_EQ(parentStatus.detail,
	         must(R"({"reason":"to_check_failed","check":"parent","os_error":64})"));
}

// 共有が無い（67）は、Windows の「無い」の表で parent_missing になる（本物の 67 は実機で
// 確認する）。
TEST(SaveCheckTreatsAMissingShareAsMissing) {
#ifdef _WIN32
	CHECK(save_target::isMissing(67));
	CHECK(save_target::isMissing(2));
	CHECK(save_target::isMissing(3));
	CHECK(save_target::isMissing(267));
	CHECK(!save_target::isMissing(53));
	CHECK(!save_target::isMissing(64));
	CHECK(!save_target::isMissing(5));
	CHECK(!save_target::isMissing(32));
	Recorder recorder;
	recorder.parent = {save_target::isMissing(67) ? Entry::Missing : Entry::Failed, 67};
	ToolStatus status;
	CHECK(!runCheck(recorder, status));
	CHECK_EQ(reasonOf(status), std::string("parent_missing"));
#else
	CHECK(save_target::isMissing(ENOENT));
	CHECK(save_target::isMissing(ENOTDIR));
	CHECK(!save_target::isMissing(EACCES));
	CHECK(!save_target::isMissing(ENAMETOOLONG));
	CHECK(!save_target::isMissing(EIO));
#endif
}

namespace {

std::string native(const TempDir &dir, std::string_view name) { return dir.sub(std::string(name)); }

void touch(const std::filesystem::path &path) { std::ofstream(path) << "x"; }

}

// この OS の本物の呼び出しで、ファイルが無い・親のフォルダが無い・
// 途中の段がファイルを「無い」と判定する。
TEST(ProbesReadTheFileSystem) {
	TempDir dir;
	std::filesystem::create_directories(dir.path() / "folder");
	touch(dir.path() / "file.vwx");
	CHECK(save_target::probeTo(native(dir, "file.vwx")).entry == Entry::File);
	CHECK(save_target::probeTo(native(dir, "folder")).entry == Entry::Directory);
	CHECK(save_target::probeTo(native(dir, "none.vwx")).entry == Entry::Missing);
	CHECK(save_target::probeParent(native(dir, "folder")).entry == Entry::Directory);
	CHECK(save_target::probeParent(native(dir, "file.vwx")).entry == Entry::File);
	CHECK(save_target::probeParent(dir.utf8Path()).entry == Entry::Directory);
	// 親のフォルダが無い。
	std::string deep = utf8(dir.path() / "none" / "a.vwx");
	CHECK(save_target::probeTo(deep).entry == Entry::Missing);
	CHECK(save_target::probeParent(native(dir, "none")).entry == Entry::Missing);
	// 途中の段がファイル（Windows は 3 か 267、POSIX は ENOTDIR）。
	std::string through = utf8(dir.path() / "file.vwx" / "a.vwx");
	Probe probe = save_target::probeTo(through);
	CHECK(probe.entry == Entry::Missing);
	CHECK(save_target::probeParent(utf8(dir.path() / "file.vwx" / "x")).entry == Entry::Missing);
	// ルートはフォルダ。
#ifdef _WIN32
	std::string root = dir.utf8Path().substr(0, 3);
	CHECK_EQ(root.substr(1), std::string(":\\"));
#else
	std::string root = "/";
#endif
	CHECK(save_target::probeParent(root).entry == Entry::Directory);
}

// identify は同一性を返す。同じファイルを指す別のパス（ハードリンク）は一致し、別のファイルと
// 存在しないパスは一致しない（open の already_open が使用する）。
TEST(IdentifyComparesTheFiles) {
	TempDir dir;
	touch(dir.path() / "file.vwx");
	touch(dir.path() / "other.vwx");
	std::error_code error;
	std::filesystem::create_hard_link(dir.path() / "file.vwx", dir.path() / "same.vwx", error);
	REQUIRE(!error);
	std::optional<save_target::FileId> file = save_target::identify(native(dir, "file.vwx"));
	REQUIRE(file.has_value());
	CHECK(save_target::identify(native(dir, "same.vwx")) == file);
	CHECK(save_target::identify(native(dir, "other.vwx")) != file);
	CHECK(!save_target::identify(native(dir, "none.vwx")).has_value());
	CHECK(!save_target::identify("").has_value());
}

// 壊れたリンクの to は既に存在するものとし、先の無いリンクの親は「無い」とする（OS 間で一致する）。
TEST(ProbesDoNotFollowTheTargetButFollowTheParent) {
	TempDir dir;
	std::filesystem::create_directories(dir.path() / "target");
	std::error_code error;
#ifdef _WIN32
	// ジャンクションは特権なしで作成できる（シンボリックリンクは特権か開発者モードを必要とする）。
	std::string command = "mklink /J \"" + utf8(dir.path() / "link") + "\" \"" +
	                      utf8(dir.path() / "target") + "\" >NUL";
	REQUIRE(std::system(command.c_str()) == 0);
#else
	std::filesystem::create_directory_symlink(dir.path() / "target", dir.path() / "link", error);
	REQUIRE(!error);
	std::filesystem::create_symlink(dir.path() / "nowhere.vwx", dir.path() / "broken.vwx", error);
	REQUIRE(!error);
	CHECK(save_target::probeTo(native(dir, "broken.vwx")).entry == Entry::File);
#endif
	CHECK(save_target::probeParent(native(dir, "link")).entry == Entry::Directory);
	std::filesystem::remove(dir.path() / "target", error);
	REQUIRE(!error);
	CHECK(save_target::probeTo(native(dir, "link")).entry != Entry::Missing);
	CHECK(save_target::probeParent(native(dir, "link")).entry == Entry::Missing);
	ToolStatus status;
	CHECK(!save_target::check(utf8(dir.path() / "link"), dir.utf8Path(), {},
	                          {[](std::string_view, std::string_view) { return false; },
	                           save_target::probeTo, save_target::probeParent},
	                          status));
	CHECK_EQ(reasonOf(status), std::string("file_exists"));
	ToolStatus parentStatus;
	CHECK(!save_target::check(utf8(dir.path() / "link" / "a.vwx"), native(dir, "link"), {},
	                          {[](std::string_view, std::string_view) { return false; },
	                           save_target::probeTo, save_target::probeParent},
	                          parentStatus));
	CHECK_EQ(reasonOf(parentStatus), std::string("parent_missing"));
}

// 「無い」の表に無い失敗は Failed（番号を保持する）。名前が長すぎる段で発生させる。
TEST(ProbesReportOtherFailures) {
	TempDir dir;
	std::string tooLong = utf8(dir.path() / std::string(300, 'a'));
	Probe target = save_target::probeTo(tooLong);
	Probe parent = save_target::probeParent(tooLong);
#ifdef _WIN32
	// Windows の番号は確認していないため、存在する・フォルダとは判定しないことのみを確認する。
	CHECK(target.entry != Entry::File && target.entry != Entry::Directory);
	CHECK(parent.entry != Entry::File && parent.entry != Entry::Directory);
#else
	CHECK(target.entry == Entry::Failed);
	CHECK_EQ(target.osError, std::int64_t{ENAMETOOLONG});
	CHECK(parent.entry == Entry::Failed);
	CHECK_EQ(parent.osError, std::int64_t{ENAMETOOLONG});
#endif
}

#ifdef _WIN32
// extended は受理しない形式（相対・ドライブ相対・ルート相対・\\.\）を空にする。
// 空の文字列の変換も空。
TEST(WindowsPathRefusesFormsItDoesNotOpen) {
	namespace windows_path = VwCli::core::windows_path;
	CHECK(windows_path::widen("").empty());
	CHECK(windows_path::narrow(L"").empty());
	CHECK(windows_path::extended("").empty());
	CHECK(windows_path::extended("a.vwx").empty());
	CHECK(windows_path::extended("C:a.vwx").empty());
	CHECK(windows_path::extended("\\a.vwx").empty());
	CHECK(windows_path::extended("\\\\.\\C:\\a.vwx").empty());
	CHECK(windows_path::extended("C:/x/a.vwx") == L"\\\\?\\C:\\x\\a.vwx");
	CHECK(windows_path::extended("\\\\s\\h\\a.vwx") == L"\\\\?\\UNC\\s\\h\\a.vwx");
	CHECK(windows_path::extended("\\\\?\\C:\\a.vwx") == L"\\\\?\\C:\\a.vwx");
	CHECK(windows_path::narrow(windows_path::widen("図面.vwx")) == "図面.vwx");
}

// \\?\ の形に変換できないパス（相対・ドライブ相対・\\.\）は、確認できない（Failed）とする。
// OS には問い合わせない。「存在しない」と返すと、上書きの検証を経ずに進むため。
// checkWindowsTo が先に拒否する形式と同じ。
TEST(ProbesRefuseFormsThatCannotBeExtended) {
	for (const char *path : {"a.vwx", "C:a.vwx", "\\a.vwx", "\\\\.\\C:\\a.vwx"}) {
		Probe target = save_target::probeTo(path);
		Probe parent = save_target::probeParent(path);
		CHECK(target.entry == Entry::Failed);
		CHECK_EQ(target.osError, std::int64_t{ERROR_INVALID_NAME});
		CHECK(parent.entry == Entry::Failed);
		CHECK_EQ(parent.osError, std::int64_t{ERROR_INVALID_NAME});
	}
}

// CON.vwx は装置ではなくファイルの名前として問い合わせる（\\?\ を付けるため「無い」）。
TEST(ProbesAskReservedNamesAsFiles) {
	TempDir dir;
	CHECK(save_target::probeTo(native(dir, "CON.vwx")).entry == Entry::Missing);
	CHECK(save_target::probeTo(native(dir, "NUL.vwx")).entry == Entry::Missing);
}

// 他のプロセスが共有を制限して開いている親でも、共有違反（32）・拒否（5）にならない。
TEST(ProbesSeeAParentThatIsHeldWithoutSharing) {
	TempDir dir;
	std::filesystem::create_directories(dir.path() / "held");
	std::wstring held = (dir.path() / "held").wstring();
	HANDLE handle = ::CreateFileW(held.c_str(), GENERIC_READ, 0, nullptr, OPEN_EXISTING,
	                              FILE_FLAG_BACKUP_SEMANTICS, nullptr);
	REQUIRE(handle != INVALID_HANDLE_VALUE);
	Probe probe = save_target::probeParent(native(dir, "held"));
	CHECK(probe.entry == Entry::Directory);
	CHECK_EQ(probe.osError, std::int64_t{0});
	CHECK(save_target::probeTo(utf8(dir.path() / "held" / "a.vwx")).entry == Entry::Missing);
	::CloseHandle(handle);
}
#endif
