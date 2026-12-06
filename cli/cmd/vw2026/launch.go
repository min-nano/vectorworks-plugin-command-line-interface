package main

import (
	"fmt"
	"runtime"

	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/edition"
	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/launch"
)

type launchCmd struct {
	App string `env:"${prefix}APP" placeholder:"NAME-OR-PATH" help:"Application or executable to start."`
}

func (launchCmd) Help() string {
	return edition.Expand(`
Launch starts Vectorworks unless the bridge is already running. It does not
wait for the bridge; run status in a loop next to wait for it ("${cmd} help
status").

It prints one of

	{"launched":true,"command":[...]}
	{"running":true,"spool":"...","launched":false}

The default application is "${product}" on macOS, started with
"open -a". On Windows it is the first of these that exists:

	%ProgramFiles%\VW${year}\Vectorworks${year}.exe
	%ProgramFiles%\${product}\Vectorworks${year}.exe

(the first is where the Japanese installer puts it by default). Launch tries
only these two paths; name any other place with --app. A value that does not
end in .app is started as an executable.

On Windows, launch asks WMI to start the executable (Win32_Process.Create,
called through Windows PowerShell), so Vectorworks is not a child of the
process that ran launch and stays out of its job objects. It gets the
environment variables of launch, and the folder of the executable as its
working folder. Launch does not wait for Vectorworks. If WMI cannot start it
(for example, the executable is missing, a security policy blocks process
creation through WMI, or Windows PowerShell is blocked or restricted to a
constrained language mode), launch writes the reason to the standard error
and exits with 1; it does not try another way to start it. If WMI does not
answer within a minute, launch exits with 1, and Vectorworks may still start.
Starting through WMI takes a few seconds, so two launch commands run at the
same time can both start Vectorworks; run one at a time.

On macOS, launch waits for "open -a" to finish (it returns once it has asked
the system to start the application; launch does not wait for Vectorworks).
If it fails, for example because no application has the name given with
--app, launch writes its message to the standard error and exits with 1.

Launch does not start a second Vectorworks. When Vectorworks is running but
the bridge is not, launch prints {"launched":true,...} and exits with 0 on
every OS, as if it had started Vectorworks: on macOS, "open -a" (used for the
default application and a value ending in .app) brings the running Vectorworks
to the front, and on Windows, launch starts nothing. Windows finds a running
Vectorworks with tasklist; if tasklist fails, launch starts the application as
if Vectorworks were not running. On any OS but Windows, an executable given
with --app is started without checking whether Vectorworks is running.

So {"launched":true,...} does not tell whether the bridge will start; run
status in a loop. It turns to 0 when Vectorworks was still starting. If it
stays at 5, either the plug-in is not loaded (for example, it is not
installed, or it was not enabled in the dialog about plug-ins from
unidentified developers), this ${cmd} runs from outside the folder of the
plug-in and looks at another spool (status shows the spool it looks at; see
"${cmd} --help"), or Vectorworks was quitting and has quit, and launch can be
run again.
`)
}

// run does not wait for the bridge: waiting is the caller's choice
// (docs/design.md「CLI のプリミティブ性の維持」). On macOS it waits only for
// open to finish.
func (c *launchCmd) run(e *env) int {
	bridge := open(e)
	if bridge == nil {
		return exitFailure
	}
	if bridge.Running {
		out := bridgeJSON(bridge)
		out["launched"] = false
		return emit(e, out)
	}
	argv, err := launch.Command(c.App)
	if err != nil {
		// 起動対象の指定（フラグと環境変数）は、それを定義するこの箇所で案内する。Windows では
		// 実行ファイルを指す。
		what := "the application"
		if runtime.GOOS == "windows" {
			what = "Vectorworks" + edition.Year + ".exe"
		}
		fmt.Fprintf(e.stderr, edition.Command+": %v; point --app ("+edition.EnvPrefix+"APP) to %s\n", err, what)
		return exitFailure
	}
	if err := e.start(argv); err != nil {
		fmt.Fprintf(e.stderr, edition.Command+": launch: %v\n", err)
		return exitFailure
	}
	return emit(e, map[string]any{"launched": true, "command": argv})
}
