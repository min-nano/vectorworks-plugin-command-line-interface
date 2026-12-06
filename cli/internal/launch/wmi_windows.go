//go:build windows

package launch

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// wmiScript は、標準入力から NUL で区切ったコマンドライン・作業フォルダ・環境変数（名前=値）を
// 読み取り、WMI の Win32_Process.Create で起動して、その戻り値とプロセス ID を空白で区切って標準出力へ
// 書き込む。例外は、その文言を標準エラーへ書き込んでコード 1 で終了する。
//
// 値は標準入力で受け取る（スクリプトに埋め込むと、パスなどの引用符の扱いを誤りうるため）。入出力は
// UTF-8 のバイト列のまま読み書きする（コンソールの文字コードに依存せず、それを変更もしないため）。先頭の
// BOM は除く（書き込む側が付けた場合に、コマンドラインの一部とならないように）。PowerShell の
// ストリームへは何も書き込まない（標準エラーが切り替えられていると進捗と例外が CLIXML で書き込まれ、
// 警告は標準出力に書き込まれるため）。環境変数を指定すると、起動されたプロセスの環境変数は指定したもの
// のみとなる。WMI の応答は wmiTimeout より短い上限で待機する。
//
// スクリプトは -Command に渡すので、二重引用符を含めない（コマンドラインの引用と干渉しないように）。
//
// 制約付き言語モード（アプリケーションの制御のポリシーによる）では .NET の型を使用できず、文言を書き込めないので、
// wmiRestricted のコードで終了する。
const wmiScript = `if ($ExecutionContext.SessionState.LanguageMode -ne 'FullLanguage') { exit 3 }
$ProgressPreference = 'SilentlyContinue'
$WarningPreference = 'SilentlyContinue'
$VerbosePreference = 'SilentlyContinue'
$InformationPreference = 'SilentlyContinue'
$ErrorActionPreference = 'Stop'
$code = 0
try {
    $buffer = New-Object IO.MemoryStream
    [Console]::OpenStandardInput().CopyTo($buffer)
    $text = [Text.Encoding]::UTF8.GetString($buffer.ToArray()).TrimStart([char]0xFEFF)
    $fields = $text.Split([char]0)
    $startup = New-CimInstance -ClassName Win32_ProcessStartup -Namespace root/cimv2 -ClientOnly -Property @{
        EnvironmentVariables = [string[]]($fields | Select-Object -Skip 2)
    }
    $result = Invoke-CimMethod -ClassName Win32_Process -MethodName Create -OperationTimeoutSec 30 -Arguments @{
        CommandLine = $fields[0]
        CurrentDirectory = $fields[1]
        ProcessStartupInformation = $startup
    }
    $text = [string]$result.ReturnValue + ' ' + [string]$result.ProcessId
    $stream = [Console]::OpenStandardOutput()
} catch {
    $text = $_.Exception.Message
    $stream = [Console]::OpenStandardError()
    $code = 1
}
$bytes = [Text.Encoding]::UTF8.GetBytes($text)
$stream.Write($bytes, 0, $bytes.Length)
$stream.Flush()
exit $code
`

// wmiRestricted は、PowerShell が制約付き言語モードで動作している場合の wmiScript の終了コード。
const wmiRestricted = 3

// wmiTimeout は PowerShell の終了を待機する上限（WMI のサービスが応答しない場合に、launch が戻らなく
// ならないように）。スクリプトは WMI の呼び出しを 30 秒で打ち切るが、接続と PowerShell の起動はその外にあるため、
// こちらでも打ち切る。
const wmiTimeout = time.Minute

// createNoWindow は、PowerShell にコンソールのウィンドウを作成させない（launch をコンソールの無い
// プロセスから実行した場合に、ウィンドウが一瞬表示されないように）。
const createNoWindow = 0x08000000

// startWMI は argv を WMI（Win32_Process.Create）で起動する。起動されたプロセスは WMI のプロバイダー
// （WmiPrvSE）の子となり、launch を実行したプロセスの子孫とならず、いずれのジョブオブジェクトにも属さない
// （WmiPrvSE のジョブにも属さないことを実機で確認した）。呼び出し元の環境によっては、その子孫として起動した
// Vectorworks 2026 が起動の途中で終了するため（docs/plugin/windows-measurements.md）。環境変数は launch
// のものを引き継がせる（直接起動していた場合と同じ環境で起動するように）。作業フォルダは実行ファイルの
// フォルダとする（呼び出し元の作業フォルダは、WMI からは到達できない場合があるため。Vectorworks は作業
// フォルダに依存せず、macOS の open -a も呼び出し元のものを引き継がない）。argv[0] は絶対パスとする（Command が
// 返すもの。WMI は相対パスを WmiPrvSE の作業フォルダから解決するため）。
//
// WMI は Windows PowerShell（OS に含まれる。初回スクリプトとフックも使用している）の Invoke-CimMethod で
// 呼び出す。PowerShell は PATH からも環境変数からも探さずに、OS のシステムフォルダのものを実行する。
func startWMI(argv []string) error {
	system, err := systemFolder()
	if err != nil {
		return fmt.Errorf("cannot find Windows PowerShell: %w", err)
	}
	exe := argv[0]
	fields := []string{commandLine(argv), filepath.Dir(exe)}
	for _, kv := range os.Environ() {
		// =C:=C:\... はドライブごとの作業フォルダで、環境変数ではないので渡さない。
		if !strings.HasPrefix(kv, "=") {
			fields = append(fields, kv)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), wmiTimeout)
	defer cancel()
	powershell := filepath.Join(system, `WindowsPowerShell\v1.0\powershell.exe`)
	cmd := exec.CommandContext(ctx, powershell, "-NoProfile", "-NonInteractive", "-Command", wmiScript)
	// PowerShell 7 が設定した PSModulePath を Windows PowerShell に渡さない（PowerShell 7 のモジュールを
	// 読み込み、Invoke-CimMethod を使用できなくなるため）。無ければ Windows PowerShell が既定のものを設定する。
	// 起動する Vectorworks には、標準入力で全ての環境変数を渡す。
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(kv), "PSMODULEPATH=") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Stdin = strings.NewReader(strings.Join(fields, "\x00"))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
	// 打ち切った後、PowerShell の標準出力・標準エラーを受け継いだプロセスが残っていても待機しない。
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.Output()
	return wmiOutcome(exe, string(out), err, stderr.String(), ctx.Err() != nil)
}

// wmiOutcome は PowerShell の結果を判定する。成功すれば（err が nil）その出力（out）を判定し、失敗すれば、その
// 標準エラー（stderr）と、上限を超えて打ち切ったか（timedOut）から誤りを組み立てる。
func wmiOutcome(exe, out string, err error, stderr string, timedOut bool) error {
	if err == nil {
		return wmiResult(exe, out)
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == wmiRestricted {
		return fmt.Errorf("WMI could not start %s: Windows PowerShell runs in a constrained "+
			"language mode (for example, an application control policy restricts it)", exe)
	}
	// 上限を超えた場合は、PowerShell が自ら失敗した場合と区別できない（打ち切ると終了コードは 1 となる）ので、
	// 時間切れとする。
	if timedOut {
		return fmt.Errorf("WMI did not answer in %s; %s may still start", wmiTimeout, exe)
	}
	// スクリプトの外の誤り（PowerShell の起動の失敗など）は CLIXML で書き込まれるので、示さない。
	if message := strings.TrimSpace(stderr); message != "" && !strings.HasPrefix(message, "#< CLIXML") {
		return fmt.Errorf("WMI could not start %s: %w: %s", exe, err, message)
	}
	return fmt.Errorf("WMI could not start %s: %w", exe, err)
}

// systemFolder はシステムフォルダを取得する関数。テストが、取得できない場合の代替に差し替える。
var systemFolder = func() (string, error) { return systemDirectory(syscall.MAX_PATH) }

// systemDirectory は Windows のシステムフォルダ（通常は C:\Windows\System32）を、size 文字の領域で OS から
// 取得する（環境変数は呼び出し元が変更しうるため）。失敗するか、領域が足りなければ（戻り値が size 以上）
// 誤りとする。
func systemDirectory(size int) (string, error) {
	proc := syscall.NewLazyDLL("kernel32.dll").NewProc("GetSystemDirectoryW")
	buf := make([]uint16, size)
	n, _, err := proc.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 || n >= uintptr(size) {
		return "", fmt.Errorf("GetSystemDirectory returned %d for %d characters: %v", n, size, err)
	}
	return syscall.UTF16ToString(buf[:n]), nil
}

// commandLine は argv を Windows のコマンドラインの規則で引用して連結する。
func commandLine(argv []string) string {
	quoted := make([]string, len(argv))
	for i, arg := range argv {
		quoted[i] = syscall.EscapeArg(arg)
	}
	return strings.Join(quoted, " ")
}

// wmiReturnValues は Win32_Process.Create の戻り値の意味（Microsoft の文書の通り）。
var wmiReturnValues = map[int]string{
	2:  "access denied",
	3:  "insufficient privilege",
	8:  "unknown failure",
	9:  "path not found",
	21: "invalid parameter",
}

// wmiResult は wmiScript の出力（戻り値とプロセス ID）を判定する。
func wmiResult(exe, out string) error {
	fields := strings.Fields(out)
	if len(fields) == 0 {
		return fmt.Errorf("WMI could not start %s: no result", exe)
	}
	code, err := strconv.Atoi(fields[0])
	if err != nil {
		return fmt.Errorf("WMI could not start %s: unexpected result %q", exe, out)
	}
	if code != 0 {
		meaning := wmiReturnValues[code]
		if meaning == "" {
			meaning = "unknown"
		}
		return fmt.Errorf("WMI could not start %s: Win32_Process.Create returned %d (%s)", exe, code, meaning)
	}
	return nil
}
