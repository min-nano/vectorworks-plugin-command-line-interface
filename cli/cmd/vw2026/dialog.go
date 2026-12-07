package main

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/dialog"
	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/edition"
)

type dialogCmd struct {
	List  dialogListCmd  `cmd:"" help:"List the dialogs that Vectorworks shows."`
	Press dialogPressCmd `cmd:"" help:"Press a button of the topmost dialog."`
}

func (dialogCmd) Help() string {
	return edition.Expand(`
Dialog reads the modal dialogs that ${product} shows and presses a button of
the topmost one, through the operating system (accessibility on macOS, window
messages on Windows), not through the bridge: it works while Vectorworks waits
for a dialog and the bridge cannot answer. It needs no session and takes none,
so it may press a dialog that the user or another caller is answering; agree
on that among the callers. ${Cmd} presses only what the caller names; neither
${cmd} nor the plug-in presses anything by itself.

Use it for dialogs that no setting suppresses (docs/recommended-settings.md):
the warning about plug-ins from an unknown developer at startup, the warning
that a backup folder could not be made after save, the substitution of
missing fonts when a drawing opens, and so on.

	${cmd} dialog list
	# {"pid":4242,"dialogs":[{"title":"","text":["..."],"buttons":[{"title":"OK","default":true,...}],"pressable":true}]}
	${cmd} dialog press default
	# {"pid":4242,"dialog":{...},"button":{"title":"OK",...},"closed":true}

On macOS, the app that runs ${cmd} (the terminal, or the app that started it)
needs the Accessibility permission (System Settings > Privacy & Security >
Accessibility). Without it, both commands exit with 7. A ${cmd} run from a
terminal counts as the terminal, so permitting ${cmd} itself does not help.

On Windows, if Vectorworks runs as administrator and ${cmd} does not, list
works but press exits with 7: run ${cmd} as administrator too.

Neither tells a dialog that a call opened from one that the user opened.
`)
}

// dialogSystem は env.dialogs が nil ならば OS の System（テストは擬似の System を渡す）。
func dialogSystem(e *env) dialog.System {
	if e.dialogs != nil {
		return e.dialogs()
	}
	return dialog.New()
}

// dialogFailed は dialog の失敗を標準エラーに書き込み、終了コードを返す。
func dialogFailed(e *env, err error) int {
	fmt.Fprintf(e.stderr, edition.Command+": %v\n", err)
	switch {
	case errors.Is(err, dialog.ErrNotRunning):
		return exitDown
	case errors.Is(err, dialog.ErrBusy):
		return exitTimeout
	case errors.Is(err, dialog.ErrNotPermitted):
		return exitNotPermitted
	case errors.Is(err, dialog.ErrNoDialog), errors.Is(err, dialog.ErrDisabled):
		return exitNothingToPress
	case errors.Is(err, dialog.ErrNoButton):
		return exitUsage
	default:
		return exitFailure
	}
}

type dialogListCmd struct{}

func (dialogListCmd) Help() string {
	return edition.Expand(`
List prints the modal dialogs of ${product}, topmost first, as
{"pid":<process>,"dialogs":[...]}. "dialogs" is empty when there is none.
Each dialog has its title (often empty), its text (the lines of its message),
its buttons, and "pressable": true only for the topmost one when it takes
input; "${cmd} dialog press" presses only that one. A window that shows only
progress (no buttons) is not listed.

Each button has its title, "default" and "cancel" (the button that Return and
Escape press; the same in every language), and "enabled". On Windows it has
"id", the identifier of the control; its meaning depends on the dialog (6 is
Cancel in one dialog and No in another), so do not press by id alone. On macOS
it may have "identifier" (action-button-N in the system alerts).

It exits with 5 when Vectorworks is not running, with 3 when Vectorworks does
not answer (busy with a long operation; that does not mean there is no
dialog), and with 7 without the permission ("${cmd} help dialog").
`)
}

func (dialogListCmd) run(e *env) int {
	list, err := dialog.Read(dialogSystem(e))
	if err != nil {
		return dialogFailed(e, err)
	}
	return emit(e, list)
}

type dialogPressCmd struct {
	Button  string  `arg:"" help:"default, cancel, title=<TITLE>, or id=<ID> (Windows)."`
	Timeout timeout `env:"${prefix}DIALOG_PRESS_TIMEOUT" default:"15" placeholder:"SECONDS" help:"How long to wait for the dialog to close (default ${default})."`
}

func (dialogPressCmd) Help() string {
	return edition.Expand(`
Press presses one button of the topmost dialog of ${product} ("pressable" in
"${cmd} dialog list") and waits up to --timeout for the dialog to close.
Name the button with

	default        the default button (Return)
	cancel         the cancel button (Escape; none on Windows except a
	               button with the id 2)
	title=<TITLE>  the button with exactly this title, such as "title=OK"
	id=<ID>        the button with this id (Windows)

Prefer default and cancel: titles change with the language. Press never uses
the close button of the window: in the dialog about plug-ins from an unknown
developer, it quits Vectorworks.

It prints {"pid":...,"dialog":{...},"button":{...},"closed":true} and exits
with 0 when the dialog closed. If it pressed the button but the dialog did not
close within --timeout, it prints the same with "closed":false and exits with 4:
the button may have worked (Vectorworks may still be busy) or not (some
dialogs ignore a disabled-looking button); check with "${cmd} dialog list".
If the check itself failed, "unchecked" holds the reason. When Vectorworks
quits after the press (the button quit it), the dialog counts as closed.
Another dialog may follow the one it closed (a failed save shows two).

It presses nothing and exits with 8 when there is no dialog to press or the
button is disabled, with 2 when no button or more than one matches, with 3
when Vectorworks does not answer, with 5 when Vectorworks is not running, and
with 7 without the permission ("${cmd} help dialog").
`)
}

// selector は press の引数を解析する。
func (c dialogPressCmd) selector() (dialog.Selector, bool) {
	switch {
	case c.Button == "default":
		return dialog.Selector{Default: true}, true
	case c.Button == "cancel":
		return dialog.Selector{Cancel: true}, true
	case strings.HasPrefix(c.Button, "title="):
		title := strings.TrimPrefix(c.Button, "title=")
		return dialog.Selector{Title: title}, title != ""
	case strings.HasPrefix(c.Button, "id="):
		id, err := strconv.Atoi(strings.TrimPrefix(c.Button, "id="))
		return dialog.Selector{ID: &id}, err == nil
	}
	return dialog.Selector{}, false
}

func (c *dialogPressCmd) run(e *env) int {
	sel, ok := c.selector()
	if !ok {
		fmt.Fprintf(e.stderr, edition.Command+": the button must be default, cancel, title=<TITLE>, or id=<ID>, not %q\n", c.Button)
		return exitUsage
	}
	pressed, err := dialog.Press(dialogSystem(e), sel, c.Timeout.duration(), e.clock())
	if err != nil {
		return dialogFailed(e, err)
	}
	code := emit(e, pressed)
	if code == exitOK && !pressed.Closed {
		if pressed.Unchecked != "" {
			fmt.Fprintf(e.stderr, edition.Command+": pressed %q, but could not check that the dialog closed: %s\n", pressed.Button.Title, pressed.Unchecked)
		} else {
			fmt.Fprintf(e.stderr, edition.Command+": pressed %q, but the dialog did not close within the timeout\n", pressed.Button.Title)
		}
		return exitNoResponse
	}
	return code
}
