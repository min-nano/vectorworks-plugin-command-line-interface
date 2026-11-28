package install

// syncDirectory は何もしない（読み取りのみで開いたディレクトリのハンドルは FlushFileBuffers で拒否される。NTFS は
// メタデータをジャーナルに書き込むため、ファイルのデータを Sync してから名前を変更すれば足りる。durable.go）。
func syncDirectory(string) error {
	return nil
}
