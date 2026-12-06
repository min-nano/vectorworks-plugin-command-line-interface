//go:build windows

package launch

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf16"
)

// wmiScript は、標準入力から NUL で区切ったコマンドライン・作業フォルダ・環境変数（名前=値）を
// 読み取り、WMI の Win32_Process.Create で起動して、その戻り値とプロセス ID を空白で区切って標準出力へ
// 書き込む。例外は、その文言を標準エラーへ書き込んでコード 1 で終了する。
//
// 値は標準入力で受け取る（スクリプトに埋め込むと、パスなどの引用符の扱いを誤りうるため）。入出力は
// UTF-8 のバイト列のまま読み書きする（コンソールの文字コードに依存せず、それを変更もしないため）。先頭の
// BOM は除く（書き込む側が付けた場合に、コマンドラインの一部とならないように）。PowerShell の
// ストリームへは何も書き込まない（標準エラーが切り替えられていると、進捗と例外が CLIXML で書き込まれるため）。
// 環境変数を指定すると、起動されたプロセスの環境変数は指定したもののみとなる。
//
// 制約付き言語モード（アプリケーションの制御のポリシーによる）では .NET の型を使用できず、文言を書き込めないので、
// wmiRestricted のコードで終了する。
const wmiScript = `if ($ExecutionContext.SessionState.LanguageMode -ne 'FullLanguage') { exit 3 }
$ProgressPreference = 'SilentlyContinue'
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
    $result = Invoke-CimMethod -ClassName Win32_Process -MethodName Create -Arguments @{
        CommandLine = $fields[0]
        CurrentDirectory = $fields[1]
        ProcessStartupInformation = $startup
    }
    $text = "$($result.ReturnValue) $($result.ProcessId)"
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

// createNoWindow は、PowerShell にコンソールのウィンドウを作成させない（launch をコンソールの無い
// プロセスから実行した場合に、ウィンドウが一瞬表示されないように）。
const createNoWindow = 0x08000000

// startWMI は argv を WMI（Win32_Process.Create）で起動する。起動されたプロセスは WMI のプロバイダー
// （WmiPrvSE）の子となり、launch を実行したプロセスの子孫とならず、いずれのジョブオブジェクトにも属さない
// （WmiPrvSE のジョブにも属さないことを実機で確認した）。呼び出し元の環境によっては、その子孫として起動した
// Vectorworks 2026 が起動の途中で終了するため（docs/plugin/windows-measurements.md）。環境変数と作業
// フォルダは launch のものを引き継がせる（直接起動していた場合と同じ環境で起動するように）。実行ファイルは
// 絶対パスにして渡す（WMI は相対パスを WmiPrvSE の作業フォルダから解決するため）。
//
// WMI は Windows PowerShell（OS に含まれる。初回スクリプトとフックも使用している）の Invoke-CimMethod で
// 呼び出す。PowerShell は PATH から探さずに、OS のフォルダのものを実行する。
func startWMI(argv []string) error {
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	systemRoot := os.Getenv("SystemRoot")
	if !filepath.IsAbs(systemRoot) {
		return fmt.Errorf("cannot find Windows PowerShell: SystemRoot is %q", systemRoot)
	}
	exe, err := filepath.Abs(argv[0])
	if err != nil {
		return err
	}
	argv = append([]string{exe}, argv[1:]...)
	fields := []string{commandLine(argv), dir}
	for _, kv := range os.Environ() {
		// =C:=C:\... はドライブごとの作業フォルダで、環境変数ではないので渡さない。
		if !strings.HasPrefix(kv, "=") {
			fields = append(fields, kv)
		}
	}
	powershell := filepath.Join(systemRoot, `System32\WindowsPowerShell\v1.0\powershell.exe`)
	cmd := exec.Command(powershell, "-NoProfile", "-NonInteractive", "-EncodedCommand", encodeCommand(wmiScript))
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
	out, err := cmd.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == wmiRestricted {
		return fmt.Errorf("WMI could not start %s: Windows PowerShell runs in a constrained "+
			"language mode (for example, an application control policy restricts it)", argv[0])
	}
	if err != nil {
		if message := strings.TrimSpace(stderr.String()); message != "" {
			return fmt.Errorf("WMI could not start %s: %w: %s", argv[0], err, message)
		}
		return fmt.Errorf("WMI could not start %s: %w", argv[0], err)
	}
	return wmiResult(argv[0], string(out))
}

// commandLine は argv を Windows のコマンドラインの規則で引用して連結する。
func commandLine(argv []string) string {
	quoted := make([]string, len(argv))
	for i, arg := range argv {
		quoted[i] = syscall.EscapeArg(arg)
	}
	return strings.Join(quoted, " ")
}

// encodeCommand は PowerShell の -EncodedCommand の値（UTF-16LE の Base64）を返す。
func encodeCommand(script string) string {
	units := utf16.Encode([]rune(script))
	raw := make([]byte, 2*len(units))
	for i, unit := range units {
		binary.LittleEndian.PutUint16(raw[2*i:], unit)
	}
	return base64.StdEncoding.EncodeToString(raw)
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
