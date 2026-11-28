package install

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// 電源断の後に、名前の変更で公開したファイルが空や半分にならないようにする。APFS と ext4 などでは、データの
// 書き出しより名前の変更のメタデータが先に永続化されうるため、書き込んだファイルは閉じる前に Sync し、名前を変更して
// 公開する前にデータの書き出しを完了する。POSIX では、作成・名前の変更をした項目そのものも、親のディレクトリを
// Sync しなければ残らないことがあるため、それも Sync する。
//
// 対象は、記録（vw2026-install.json）・uninstall の標識・展開したプラグインのファイル。zip そのものは展開した後に
// 削除するため Sync しない（途中で電源が落ちても、次回が構築の場所ごと削除して取得し直す）。

// syncFile・syncEntry・syncDir は、テストが差し替えて、呼び出される順序を検証する（電源断は再現できないため）。
//
// mac の File.Sync（F_FULLFSYNC）は装置のキャッシュごと書き出すため重い。展開したファイル（数が多い）は
// syncEntry（mac は fsync のみ）とし、装置のキャッシュからの書き出しは、その後の記録の Sync（syncFile）と
// ディレクトリの Sync（syncDir。いずれも F_FULLFSYNC）が一括して行う。F_FULLFSYNC は、それ以前に fsync した
// ファイルのデータも装置のキャッシュから書き出すため、置換の前に、展開した全てのファイルのデータと項目が
// 永続化される。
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

// mkdirAllSynced は mkdirAll と同じく作成し、作成した段の項目も、親のディレクトリを Sync して残す（作成した直後の
// フォルダへ移動したものが、電源断の後にフォルダごと失われないように。内容は、移動する側が Sync する）。
// 親の Sync に失敗すれば（受け付けない場合を除く）、その誤りを返す（作成した直後のフォルダへの移動が、電源断に
// 備えられない状態で進まないように）。
func mkdirAllSynced(path string, perm fs.FileMode) error {
	path = filepath.Clean(path)
	// 作成する前に、存在しない段のうち最上位を求める。存在しない以外の理由で確認できない段に達したら、そこで
	// 止める（その段の親を開けるとは限らないため。根は存在する）。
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
		if err := syncDir(filepath.Dir(current)); err != nil {
			return err
		}
		if current == first {
			break
		}
	}
	return nil
}

// syncMoves は、名前の変更の後に、移動先・移動元の親のディレクトリを dirs の順に Sync する（移動先を先に並べ、
// 移動元から消えたことのみが残らないようにする）。失敗しても移動は完了しており、巻き戻す理由にならないため、
// 誤りは無視する。
func syncMoves(dirs ...string) {
	for _, dir := range dirs {
		_ = syncDir(dir)
	}
}

// syncTree は root とその下の全てのディレクトリを syncDir する（展開したプラグインを置換で公開する前に、
// 項目が全て残るように）。ファイルのデータは、書き込んだ際に syncEntry している。
func syncTree(root string) error {
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			return nil
		}
		return syncDir(path)
	})
}
