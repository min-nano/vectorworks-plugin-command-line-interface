#include "core/SaveTarget.h"

#include "core/WindowsPath.h"

#ifndef NOMINMAX
#define NOMINMAX
#endif
#ifndef WIN32_LEAN_AND_MEAN
#define WIN32_LEAN_AND_MEAN
#endif
#include <windows.h>

// save の保存先をファイルシステムに問い合わせる関数の Windows の実装
// （docs/plugin/save-target.md「状態の検証」）。いずれも \\?\ を付けて問い合わせるため、CON.vwx
// などをデバイスではなくファイルの名前として問い合わせ、MAX_PATH で失敗することもない。

namespace VwCli::core::save_target {

namespace {

Probe failure(DWORD error) {
	auto code = static_cast<std::int64_t>(error);
	return {isMissing(code) ? Entry::Missing : Entry::Failed, code};
}

// unformed は、\\?\ の形に変換できないパス（相対・ドライブ相対・\\.\ など）に対する結果。
// OS に問い合わせずに、確認できない（ERROR_INVALID_NAME）とする。
// 空のパスを OS に渡すと「存在しない」と返す場合があり、確認を経ずに既存のファイルを
// 上書きすることを防ぐため、失敗とする。checkWindowsTo がこれらの形式を先に拒否するため、
// 通常は到達しない（2 つの関数の判定が一致しない場合の防止策）。
Probe unformed() { return {Entry::Failed, static_cast<std::int64_t>(ERROR_INVALID_NAME)}; }

}

bool isMissing(std::int64_t osError) {
	// 2 ERROR_FILE_NOT_FOUND・3 ERROR_PATH_NOT_FOUND・67 ERROR_BAD_NET_NAME（サーバーに共有が
	// 存在しない）・267 ERROR_DIRECTORY（途中の段がファイル）。
	return osError == ERROR_FILE_NOT_FOUND || osError == ERROR_PATH_NOT_FOUND ||
	       osError == ERROR_BAD_NET_NAME || osError == ERROR_DIRECTORY;
}

Probe probeTo(const std::string &path) {
	// GetFileAttributesW はリパースポイントをたどらない
	// （壊れたリンク・ジャンクションも存在するものとする）。
	std::wstring wide = windows_path::extended(path);
	if (wide.empty()) {
		return unformed();
	}
	DWORD attributes = ::GetFileAttributesW(wide.c_str());
	if (attributes == INVALID_FILE_ATTRIBUTES) {
		return failure(::GetLastError());
	}
	return {(attributes & FILE_ATTRIBUTE_DIRECTORY) != 0 ? Entry::Directory : Entry::File, 0};
}

namespace {

// information
// はリパースポイントをたどって開き、情報を読む（参照先の無いリンク・ジャンクションの親は
// 「無い」）。要求するアクセスを 0 とし、共有を全て許可するため、他のプロセスが共有を制限して開いて
// いるフォルダでも 32・5 とならない。失敗すれば偽を返し、error に番号を書き込む（\\?\ の形に
// 変換できないパスは ERROR_INVALID_NAME。unformed と同じ）。
bool information(const std::string &path, BY_HANDLE_FILE_INFORMATION &info, DWORD &error) {
	std::wstring wide = windows_path::extended(path);
	if (wide.empty()) {
		error = ERROR_INVALID_NAME;
		return false;
	}
	HANDLE handle =
	    ::CreateFileW(wide.c_str(), 0, FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE,
		              nullptr, OPEN_EXISTING, FILE_FLAG_BACKUP_SEMANTICS, nullptr);
	if (handle == INVALID_HANDLE_VALUE) {
		error = ::GetLastError();
		return false;
	}
	BOOL read = ::GetFileInformationByHandle(handle, &info);
	error = read ? 0 : ::GetLastError();
	::CloseHandle(handle);
	return read != 0;
}

}

Probe probeParent(const std::string &path) {
	BY_HANDLE_FILE_INFORMATION info{};
	DWORD error = 0;
	if (!information(path, info, error)) {
		return failure(error);
	}
	return {(info.dwFileAttributes & FILE_ATTRIBUTE_DIRECTORY) != 0 ? Entry::Directory
	                                                                : Entry::File,
	        0};
}

std::optional<FileId> identify(const std::string &path) {
	BY_HANDLE_FILE_INFORMATION info{};
	DWORD error = 0;
	if (!information(path, info, error)) {
		return std::nullopt;
	}
	return FileId{info.dwVolumeSerialNumber,
	              (static_cast<std::uint64_t>(info.nFileIndexHigh) << 32) | info.nFileIndexLow};
}

}
