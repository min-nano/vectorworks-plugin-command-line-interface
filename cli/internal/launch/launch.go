// Package launch は Vectorworks を起動する。
//
// 起動は OS の標準の方法のみに依存する。macOS は `open -a`（既に動作していれば前面に表示
// するのみで、2 つ目は起動しない）。Windows は既定のインストール先の実行ファイルを WMI
// （Win32_Process.Create）で起動し、既に動作していれば起動しない（実行ファイルを起動すると 2 つ目が
// 起動しうる）。いずれも既に動作していた場合を成功とし、OS によって結果を変更しない。Windows で
// WMI を使用する理由は startWMI にある。
// Windows の既定のインストール先は defaultWindowsExes の固定の候補のみを順に試行し、それ以外の場所は
// 探索しない（他の場所は app で明示する）。
// app で明示でき、.app で終わらなければ実行ファイルとしてそのまま起動する（テスト用の代替
// プログラムもこの経路）。app をいずれの指定（フラグ・環境変数）で受け取るかは呼び出し元が決定し、
// エラーの案内も呼び出し元が付ける。
package launch

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/edition"
)

// DefaultMacApp は macOS で起動するアプリの名前（Vectorworks 2026。2025 の CLI は
// Vectorworks 2025）。プラグインはその版用なので、その版のみを起動する（別の版ではプラグインが
// 読み込まれない）。
const DefaultMacApp = edition.Product

// defaultWindowsExes は Windows の既定のインストール先の実行ファイル（%ProgramFiles% の下。
// 2025 の CLI は 2025）を、試行する順に並べたもの。日本語版のインストーラーの既定のフォルダは
// VW2026 であることを確認した。他の地域の版のインストーラーの既定は確認していないが、製品の名前
// （Vectorworks 2026）のフォルダと見込まれるので、こちらも試行する（docs/plugin/editions.md）。
var defaultWindowsExes = []string{
	`VW` + edition.Year + `\Vectorworks` + edition.Year + `.exe`,
	edition.Product + `\Vectorworks` + edition.Year + `.exe`,
}

// macOpen は macOS で起動に使用するコマンド。テストが、終了の仕方を指定できる代替のプログラムに
// 差し替える。
var macOpen = "/usr/bin/open"

// Command は起動するコマンド（argv）を返す。
func Command(app string) ([]string, error) {
	return command(runtime.GOOS, app)
}

// command は goos での Command（テストが、実行中の OS に依存しない経路 ― macOS・未対応の OS
// ― をいずれの OS でも検証する。Windows の経路は %ProgramFiles% と区切り文字に
// 依存するので、Windows でのみ検証する）。
func command(goos, app string) ([]string, error) {
	if app != "" && !(goos == "darwin" && strings.HasSuffix(strings.TrimRight(app, "/"), ".app")) {
		if info, err := os.Stat(app); err != nil || info.IsDir() {
			return nil, fmt.Errorf("%s is not a file", app)
		}
		// 絶対パスにして返す（出力する command が、作業フォルダに依存せずに起動したものを示すように）。
		abs, err := filepath.Abs(app)
		if err != nil {
			return nil, err
		}
		return []string{abs}, nil
	}
	switch goos {
	case "darwin":
		if app == "" {
			app = DefaultMacApp
		}
		return []string{macOpen, "-a", app}, nil
	case "windows":
		tried := make([]string, 0, len(defaultWindowsExes))
		for _, rel := range defaultWindowsExes {
			exe := filepath.Join(os.Getenv("ProgramFiles"), rel)
			if info, err := os.Stat(exe); err == nil && !info.IsDir() {
				return []string{exe}, nil
			}
			tried = append(tried, exe)
		}
		return nil, fmt.Errorf("%s was not found at %s", edition.Product, strings.Join(tried, " or "))
	default:
		return nil, errors.New("launching Vectorworks is not supported on this OS")
	}
}

// Start は起動して切り離す（CLI が終了しても Vectorworks は残る。macOS の open は下記の通り終了を
// 待機する）。Windows は WMI で起動し（startWMI）、WMI が起動を受け付けたか否かのみを判定する（起動
// された側の終了は待機しない）。WMI で起動できなければ（WMI か PowerShell がポリシーで制限されている・
// 作業フォルダに WMI から到達できないなど）、直接起動する（WMI を使用する前と同じく、その環境でも起動
// できるように）。但し WMI の応答を待機する上限を超えた場合は、WMI が起動を受け付けた可能性があるので、
// 直接は起動しない（2 つ目を起動しないように）。Windows で同一の実行ファイルが既に動作していれば、
// 2 つ目を起動せずに成功とする（macOS の open -a が前面に表示するのみで成功するのと統一し、呼び出し元が
// OS ごとに区別しなくて済むように）。
//
// macOS の open -a は、起動を依頼した時点で終了する（-W を付けないため、Vectorworks の起動や終了は
// 待機しない）。その終了を待機し、失敗すれば（アプリが見つからない・--app の誤りなど）open の
// 標準エラーの文言を付けて誤りを返す（成功と応答すると、呼び出し元は status の待機の上限まで
// 待機してから、起動しなかったことを知るため）。待機に上限は設けない（open が依頼の途中で戻らない
// 場面は確認されておらず、上限を超えて成功と応答すると、失敗を検出できなくなるため）。
func Start(argv []string) error {
	if argv[0] != macOpen && runtime.GOOS == "windows" {
		if windowsRunning(argv[0]) {
			return nil
		}
		err := wmiStart(argv)
		if err == nil || errors.Is(err, errWMITimeout) {
			return err
		}
		if direct := startDirect(argv); direct != nil {
			return fmt.Errorf("%w; starting it directly also failed: %v", err, direct)
		}
		return nil
	}
	if argv[0] != macOpen {
		return startDirect(argv)
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	detach(cmd)
	return runOpen(cmd)
}

// errWMITimeout は、WMI の応答を待機する上限を超えたことを示す（startWMI）。
var errWMITimeout = errors.New("WMI did not answer in time")

// wmiStart は Windows で起動に使用する関数。テストが、WMI で起動できない場合と応答しない場合の代替に
// 差し替える。
var wmiStart = startWMI

// startDirect は argv を呼び出し元の子として起動し、切り離す。
func startDirect(argv []string) error {
	cmd := exec.Command(argv[0], argv[1:]...)
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// runOpen は open を実行して終了を待機し、失敗すればその標準エラーの文言を付けた誤りを返す。コマンドは
// 引数ごとに引用符で囲んで示す（既定のアプリの名前は空白を含むため）。
//
// 標準エラーは一時ファイルで受け取る（パイプで受け取ると、open が終了しても、その標準エラーを受け継いだ
// 子のプロセスが残っている間は待機が終わらないため。ファイルならば open の終了のみを待機する）。一時ファイルを
// 作成できなければ、標準エラーを受け取らずに実行する（文言を示せないのみで、起動は妨げない）。
func runOpen(cmd *exec.Cmd) error {
	var output []byte
	if stderr, err := os.CreateTemp("", edition.Command+"-open-*"); err == nil {
		defer func() {
			_ = stderr.Close()
			_ = os.Remove(stderr.Name())
		}()
		cmd.Stderr = stderr
	}
	if err := cmd.Run(); err != nil {
		if stderr, ok := cmd.Stderr.(*os.File); ok {
			output, _ = os.ReadFile(stderr.Name())
		}
		if message := strings.TrimSpace(string(output)); message != "" {
			return fmt.Errorf("%q: %w: %s", cmd.Args, err, message)
		}
		return fmt.Errorf("%q: %w", cmd.Args, err)
	}
	return nil
}

// windowsRunning は Windows で同一の実行ファイルが動作しているか（判明しなければ false）。
func windowsRunning(exe string) bool {
	name := filepath.Base(exe)
	out, err := exec.Command("tasklist", "/FI", "IMAGENAME eq "+name, "/NH", "/FO", "CSV").Output()
	if err != nil {
		return false
	}
	return strings.Contains(strings.ToLower(string(out)), `"`+strings.ToLower(name)+`"`)
}
