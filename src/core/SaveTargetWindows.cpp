#include "core/SaveTarget.h"

#include "core/WindowsPath.h"

#ifndef NOMINMAX
#define NOMINMAX
#endif
#ifndef WIN32_LEAN_AND_MEAN
#define WIN32_LEAN_AND_MEAN
#endif
#include <cstring>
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

// openShared はリパースポイントをたどってパスを開く（参照先の無いリンク・ジャンクションの
// 親は「無い」）。要求するアクセスを 0 とし、共有を全て許可するため、他のプロセスが共有を
// 制限して開いているフォルダでも 32・5 とならない。失敗すれば INVALID_HANDLE_VALUE を返し、
// error に番号を書き込む（\\?\ の形に変換できないパスは ERROR_INVALID_NAME。unformed と
// 同じ）。
HANDLE openShared(const std::string &path, DWORD &error) {
	std::wstring wide = windows_path::extended(path);
	if (wide.empty()) {
		error = ERROR_INVALID_NAME;
		return INVALID_HANDLE_VALUE;
	}
	HANDLE handle =
	    ::CreateFileW(wide.c_str(), 0, FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE,
		              nullptr, OPEN_EXISTING, FILE_FLAG_BACKUP_SEMANTICS, nullptr);
	if (handle == INVALID_HANDLE_VALUE) {
		error = ::GetLastError();
	}
	return handle;
}

// information は openShared で開き、GetFileInformationByHandle で情報を読む。失敗すれば偽を
// 返し、error に番号を書き込む。
bool information(const std::string &path, BY_HANDLE_FILE_INFORMATION &info, DWORD &error) {
	HANDLE handle = openShared(path, error);
	if (handle == INVALID_HANDLE_VALUE) {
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

// identify は 128 ビットのファイルの ID（FILE_ID_INFO）を読む。GetFileInformationByHandle の
// 64 ビットのインデックスは、ReFS では一意であることが保証されない（Microsoft の
// BY_HANDLE_FILE_INFORMATION の説明）。ID が 0 のもの（ID を返さないネットワークの共有）は
// 同一性を判定できないものとして無いとする（別のファイルと一致させない）。
std::optional<FileId> identify(const std::string &path) {
	DWORD error = 0;
	HANDLE handle = openShared(path, error);
	if (handle == INVALID_HANDLE_VALUE) {
		return std::nullopt;
	}
	FILE_ID_INFO info{};
	BOOL read = ::GetFileInformationByHandleEx(handle, FileIdInfo, &info, sizeof(info));
	::CloseHandle(handle);
	std::uint64_t high = 0;
	std::uint64_t low = 0;
	static_assert(sizeof(info.FileId.Identifier) == sizeof(high) + sizeof(low));
	std::memcpy(&low, info.FileId.Identifier, sizeof(low));
	std::memcpy(&high, info.FileId.Identifier + sizeof(low), sizeof(high));
	bool usable = read != 0 && (high != 0 || low != 0);
	return usable ? std::optional<FileId>(FileId{info.VolumeSerialNumber, high, low})
	              : std::nullopt;
}

}
