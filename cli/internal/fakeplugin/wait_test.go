package fakeplugin

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/spool"
)

// 存在しない以外の理由で開けない待機標識は、確認できない。掃除はその id のファイルを残置し、要求は
// 実行せずに no_wait で応答する（プラグインの BridgeKeepsTheFilesOfAWaitItCannotCheck と同じ）。
// root は権限を無視して開けるため検証しない。
func TestWaitThatCannotBeChecked(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a file that the user cannot open")
	}
	dir := t.TempDir()
	wait := filepath.Join(dir, "u"+spool.WaitSuffix)
	response := filepath.Join(dir, "u"+spool.ResponseSuffix)
	for _, path := range []string{wait, response} {
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(wait, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(wait, 0o600) })
	if state := waitStateOf(wait); state != waitUnknown {
		t.Fatalf("state %d", state)
	}
	sweep(dir)
	for _, path := range []string{wait, response} {
		if _, err := os.Lstat(path); err != nil {
			t.Errorf("removed %s", filepath.Base(path))
		}
	}
}

// 通常のファイルでない待機標識（フォルダ）は存在しないものとする（いずれの OS でも同じ）。
func TestWaitThatIsAFolderIsMissing(t *testing.T) {
	dir := t.TempDir()
	wait := filepath.Join(dir, "d"+spool.WaitSuffix)
	if err := os.Mkdir(wait, 0o700); err != nil {
		t.Fatal(err)
	}
	if state := waitStateOf(wait); state != waitMissing {
		t.Fatalf("state %d", state)
	}
}
