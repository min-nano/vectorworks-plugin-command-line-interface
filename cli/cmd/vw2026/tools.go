package main

import (
	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/edition"
	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/spool"
)

type toolsCmd struct {
	Timeout timeout `env:"${prefix}TOOLS_TIMEOUT" default:"30" placeholder:"SECONDS" help:"How long to wait for the response (default ${default})."`
}

func (toolsCmd) Help() string {
	return edition.Expand(`
Tools prints the tools that "${cmd} call" can call, as the plug-in lists them;
docs/plugin/tools.md describes them.

	{"protocol":...,"tools":[{"name":"ping","description":"...","inputSchema":{...},"kind":"read"},...]}

Each tool has its name, a description, the JSON Schema of its arguments
(inputSchema), and its kind: read (only reads), write (changes the drawing),
or app (works on Vectorworks, its files, or its windows, but does not change
the drawing). For app, the undo and redo history, whether the drawing needs
saving, and the updates that Vectorworks makes for output and records in no
undo step (such as redrawing out-of-date viewports when exporting a PDF, as
the Vectorworks menus do) do not count as changing the drawing. A tool of kind
write or app runs only in a session (see "${cmd} help session").

The list also has the tools of other plug-ins (providers) that "${cmd}
install" installed with a cli-tools.json, named <provider>.<name> after their
folder, and then "providers" tells for each of them whether the plug-in could
read its cli-tools.json: listed (with "skipped" for the tools it left out and
why) or invalid ("error" tells why). docs/plugin/interop.md describes them.

Tools runs for every call, in a session or not, and even while Vectorworks is
quitting or (on macOS) shows a modal dialog of its own. While another tool runs (saving a large drawing, for example), tools
waits behind it like every other call and exits with 3 when --timeout runs out.
On Windows, while a tool shows a dialog, the plug-in refuses it with busy like
every other call, and tools exits with 23. It prints and exits as call does,
with the same exit codes ("${cmd} help call").
`)
}

func (c *toolsCmd) run(e *env) int {
	return callReserved(e, spool.ToolTools, "", c.Timeout)
}
