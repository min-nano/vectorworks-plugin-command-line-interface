package install

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// 電源断の後に、install が完了したのに正常に動作しないプラグイン（空の記録・内容の欠けたモジュール）が現れない
// ようにする。APFS と ext4 などでは、データの書き出しより名前の変更が先に永続化されうるため、書き込んだファイルは
// 閉じる前に Sync し、名前を変更して公開する前にデータの書き出しを完了する。これは保証する（Sync を受け付けない
// ファイルシステムを除き、Sync に失敗すれば失敗とする）。
//
// 名前の変更・作成・削除の順序（ディレクトリの項目）は、親のディレクトリを Sync して永続化を促すが、保証はしない
// （最善の努力。ディレクトリの Sync の失敗は無視する）。電源断で直前の名前の変更の一部が失われることは保証の
// 範囲外とする（その場合も、残ったファイルの内容は欠けない）。
//
// 対象は、記録（vw2026-install.json）・uninstall の標識・展開したプラグインのファイル。zip そのものは展開した後に
// 削除するため Sync しない（途中で電源が落ちても、次回が構築の場所ごと削除して取得し直す）。

// syncFile・syncEntry・syncDir は、テストが差し替えて、呼び出される順序を検証する（電源断は再現できないため）。
//
// mac の File.Sync（F_FULLFSYNC）は装置のキャッシュごと書き出すため重い。展開したファイル（数が多い）は
// syncEntry（mac は fsync のみ）とし、装置のキャッシュからの書き出しは、展開の後に書き込む記録の Sync
// （syncFile。F_FULLFSYNC）が一括して行う。F_FULLFSYNC は、それ以前に fsync したファイルのデータも装置の
// キャッシュから書き出すため、置換の前に、展開した全てのファイルのデータが永続化される。
var (
	syncFile  = (*os.File).Sync
	syncEntry = fsyncEntry
	syncDir   = syncDirectory
)

// writeSynced は os.WriteFile と同じく書き込み、閉じる前に Sync する（writeFile の既定）。
func writeSynced(name string, data []byte, perm fs.FileMode) error {
	file, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	if err == nil {
		err = ignoreUnsupported(syncFile(file))
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	return err
}

// mkdirAllSynced は mkdirAll と同じく作成し、作成した段の親のディレクトリを Sync する（最善の努力。作成した直後の
// フォルダへ移動したものが、電源断の後にフォルダごと失われにくいように。Sync の失敗は無視する）。
func mkdirAllSynced(path string, perm fs.FileMode) error {
	path = filepath.Clean(path)
	// 作成する前に、存在しない段のうち最上位を求める（存在しない以外の理由で確認できない段に達したら止める。根は
	// 存在する）。
	first := ""
	for current := path; filepath.Dir(current) != current; current = filepath.Dir(current) {
		if _, err := os.Lstat(current); !errors.Is(err, fs.ErrNotExist) {
			break
		}
		first = current
	}
	if err := mkdirAll(path, perm); err != nil {
		return err
	}
	for current := path; first != ""; current = filepath.Dir(current) {
		_ = syncDir(filepath.Dir(current))
		if current == first {
			break
		}
	}
	return nil
}

// syncMoves は、名前の変更・作成・削除の後に、親のディレクトリを dirs の順に Sync する（最善の努力。移動先を
// 先に並べ、移動元から消えたことのみが残りにくいようにする。Sync の失敗は無視する）。
func syncMoves(dirs ...string) {
	for _, dir := range dirs {
		_ = syncDir(dir)
	}
}

// syncTree は root とその下の全てのディレクトリを syncDir する（最善の努力。展開したプラグインを置換で公開する
// 前に、項目が全て残りやすいように。Sync と走査の失敗は無視する）。ファイルのデータは、書き込んだ際に syncEntry
// している。
func syncTree(root string) {
	_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && entry.IsDir() {
			_ = syncDir(path)
		}
		return nil
	})
}
