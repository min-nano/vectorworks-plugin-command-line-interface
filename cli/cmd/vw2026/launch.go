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
installed, or it was not enabled in the dialog about plug-ins from an
unknown developer), this ${cmd} runs from outside the folder of the
plug-in and looks at another spool (status shows the spool it looks at; see
"${cmd} --help"), or Vectorworks was quitting and has quit, and launch can be
run again.

Starting without a person. While Vectorworks starts, it may show the dialog
about plug-ins from an unknown developer: on every start while one of them is
disabled, and about once a day otherwise. No setting suppresses it
(docs/recommended-settings.md), and Vectorworks does not finish starting until
it is answered. The tools are refused with 23 (busy) meanwhile. ${Cmd} and the
plug-in do not answer it by themselves; a caller that starts Vectorworks
unattended (a script or an AI agent) follows these steps:

	1. If Vectorworks was just quit, wait until its process is gone:
	   run "${cmd} dialog list" about once a second until it exits
	   with 5, while it exits with 0 or 3. The process stays for a
	   while after status turns to 5, and a launch meanwhile prints
	   {"launched":true,...} and exits with 0 but starts nothing. Stop
	   and ask a person on any other exit status (7: no permission, see
	   below) or after about two minutes.
	2. Run launch.
	3. Run status in a loop until it exits with 0 ("${cmd} help status");
	   stop and ask a person on any other exit status than 0 and 5
	   (1: the spool cannot be located).
	   If it stays at 5 for more than a minute and "${cmd} dialog list"
	   shows the dialog about plug-ins from an unknown developer, cli
	   itself is disabled: stop, and ask a person to enable cli in that
	   dialog and to restart Vectorworks. If it stays at 5 for more than
	   two minutes with no such dialog, the bridge does not start (see
	   above): stop and ask a person.
	4. Run "${cmd} call ping" about once a second until its result has
	   "started":true (Vectorworks has finished starting). Each time it
	   answers "started":false, or exits with 23 or 3, run
	   "${cmd} dialog list" and look at the topmost dialog
	   ("pressable":true). If there is none, Vectorworks is still
	   starting (the splash screen, or waiting for Cineware). If it is
	   the dialog about plug-ins from an unknown developer, press
	   Continue with "${cmd} dialog press default", but only on the
	   condition below; otherwise stop and ask a person. Any other
	   dialog is not part of starting: decide from its text
	   (docs/recommended-settings.md) or ask a person. If dialog list
	   itself exits with 3, Vectorworks is busy (that does not mean
	   there is no dialog): run it again about a second later. If it
	   exits with 1 (on macOS, right after the dialog appears, it may
	   fail once with an AX error), run it again a second later, and
	   stop and ask a person if it fails again. Stop and ask a person
	   on 7 (no permission). If the result of ping keeps "notification_registered":
	   false, "started" cannot turn true: stop and ask a person. Give up
	   after about five minutes, and ask a person. (A
	   plug-in that does not put "started" in the result of ping is
	   older than this routine: update cli.)
	5. For each plug-in you need, call one of its read tools. If it
	   fails with the reason provider_unavailable, the plug-in is not
	   loaded (it is disabled): ask a person to enable it and restart
	   Vectorworks. "${cmd} tools" does not tell: it lists a plug-in
	   from its files on disk, as "listed", even when it is disabled.

The dialog about plug-ins from an unknown developer is the one whose default
button is Continue and that also has Quit and a disabled Enable button
(docs/recommended-settings.md gives their Japanese titles). Closing it
rewrites the record of enabled plug-ins: Continue while every plug-in is
enabled keeps the record, but Continue (or Quit) while one of them is
disabled was seen to empty it, so that cli and the other plug-ins may be
disabled on the next start. Neither the names in the dialog nor whether they
are enabled can be read, and Enable cannot be pressed (it is disabled until a
row is selected). Step 5 checks only the plug-ins you call, not the rest of
the folder. So press Continue without a person only when every plug-in in
the folder of plug-ins is known to be enabled: since a start that showed no
such dialog (a disabled plug-in makes it appear on every start), or since a
person last saw in the dialog that all of them were enabled, no plug-in has
been added or put in a new folder (an update by "${cmd} install" keeps the
folder, and so the record). Then the dialog is the one shown about once a
day. Otherwise a person enables
the plug-ins in the dialog and restarts Vectorworks.

On macOS, "${cmd} dialog" needs the Accessibility permission for the app that
runs ${cmd}, once ("${cmd} help dialog"); it exits with 7 without it. Never
close the dialog with the close button of its window: that quits Vectorworks.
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
