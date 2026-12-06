package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/edition"
	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/install"
)

type installCmd struct {
	Plugin string `arg:"" placeholder:"NAME@TAG" help:"Plug-in to install and its tag, such as cli@latest."`
	Check  bool   `env:"${prefix}INSTALL_CHECK" negatable:"" help:"Only tell whether a new build is available; change nothing."`
	Live   bool   `env:"${prefix}INSTALL_LIVE" negatable:"" help:"While Vectorworks runs, replace only the parts the plug-in declares replaceable (live.paths), if its shell is the same."`
	// sep:"none" で、URL をコンマで分割しない（kong は既定で、引数と環境変数の値をコンマで
	// 分割する）。空白で分割するのは run の中（URL は空白を含まない）。
	Registry []string `env:"${prefix}REGISTRY" sep:"none" placeholder:"URL" help:"Registry (an https:// or a file:// URL) to look the name up in after the default one (repeatable; spaces separate several; an empty value is wrong usage)."`

	// 初回スクリプトのみが渡す --plugins-dir（pluginsDirFlag）
	pluginsDirFlag `embed:""`
}

func (installCmd) Help() string {
	return edition.Expand(`
Install installs one plug-in, or updates it, from its release
(docs/plugin/install-and-update.md). The same command installs cli itself
and any other plug-in in a registry (docs/registry.md). Both the name and the
tag are required; there is no default tag.

	${cmd} install cli@latest
	${cmd} install cli@dev-feature-x-61-a1b2c3d
	${cmd} install cli@latest --check
	${cmd} install my-plugin@latest --live --registry https://example.com/plugins.json
	${cmd} install my-plugin@2026.3.1 --registry https://example.com/plugins.json
	${cmd} install my-plugin@2026.3.1 --registry file:///Users/me/plugins.json

Install looks the name up in the registry built into ${cmd}, then in each
--registry in order, and uses the first one that has it. A registry is an
https:// or a file:// URL; write a path as file:///... (on Windows
file:///C:/...), with %20 for a space. --registry can be repeated, and spaces
separate registries in a value (a URL has no space), so ${prefix}REGISTRY can
hold several. The first rule of that entry
that matches the tag gives the manifest; the manifest gives the zip and its
sha256. The plug-in goes into <Plug-Ins>/<NAME>/ with a record of the install
(${cmd}-install.json), replacing the folder as a whole, and then its install
hook runs: for cli, the hook puts ${cmd} on the PATH. Install does not touch a
folder of that name that ${cmd} did not install, or that came from another
registry. A plug-in other than cli goes only into a folder of plug-ins that
has cli; install checks this before whether Vectorworks is running, so it fails
with 1 for a folder without cli even while Vectorworks is running. If cli is
missing because an install or uninstall of cli stopped halfway, quit
Vectorworks and finish that first with the first-time script (with
--plugins-dir for a folder other than the default; see below).

When the installed plug-in already has the tag (and the target), install
neither downloads the zip nor replaces the folder: it runs the install hook of
the installed version again and prints up_to_date (this also finishes an
install whose hook failed while Vectorworks started: once the hook succeeds, it
cleans up the previous version left in the work folder). To reinstall the same
tag, uninstall first. The tag latest names whatever the release calls latest, so
install fetches the manifest to learn the tag.

Install changes nothing while Vectorworks is running with the bridge (it holds
the lock in <Plug-Ins>/cli/spool/): it prints {"outcome":"vectorworks_running"}
and exits with 6, even for the same tag (--live, below, is the exception). It does not quit Vectorworks and does
not wait; quit Vectorworks first (see "${cmd} --help" for the sequence). --check
works while Vectorworks runs. When it cannot read that lock (other than because
it is not there), it cannot tell whether Vectorworks runs, so it changes
nothing and exits with 1.

--live updates a plug-in split into a shell (the module Vectorworks loads) and
parts the shell loads itself, without quitting Vectorworks. Its manifest
declares, for each target, "live": {"shell": "<id>", "paths": [...]}: the id
of the shell and the files or folders that can be replaced while Vectorworks
runs. With --live, while Vectorworks runs, install replaces only those paths
when the installed version and the new one declare the same shell and the same
set of paths: it moves the installed ones out in the reverse of their order,
then puts the new ones in in the order of the new manifest, by renaming. It
changes nothing else in the folder and runs no hook; the shell loads the new
parts when it next loads them. It prints "live":true. When it cannot (another
shell, other paths, not installed, or what an earlier install left), it changes
nothing, prints {"outcome":"vectorworks_running",...,"message":"..."} with the
reason, and exits with 6: quit Vectorworks and install as usual. For the
installed tag it prints up_to_date without running the hook. While Vectorworks
does not run, --live installs as usual (replacing the whole folder). --check
prints "live":true when an available build can be installed with --live.

It prints one line of JSON with one of these outcomes:

	{"outcome":"installed","name":"cli","requested":"latest","tag":"...",
	 "target":"...","registry":"default","plugins_dir":"...","hook":{...}}
	{"outcome":"up_to_date",...}
	{"outcome":"available",...}
	{"outcome":"vectorworks_running",...}
	{"outcome":"failed","name":"...","message":"..."}

With --check, "available" means a new build is available, none is installed, or
the installed one has not finished installing (its hook has not succeeded). In
the last case, run install with the installed tag first: while the previous
version waits in the work folder, install refuses another tag (the message says
how to give the pending version up by hand). "hook" is the output of the hook (a
JSON object), absent when the plug-in has none. On a failure (cannot download,
the sha256 does not match, the zip is wrong, the folder cannot be replaced, the
hook failed), install leaves <Plug-Ins> as it was, except for what the hook
changed outside the folder, writes the reason to the standard error too, and
exits with 1. The exception is a hook that fails while Vectorworks starts:
Vectorworks may use the new version, so install leaves it in <Plug-Ins>, says so
in the message, and exits with 1; quit Vectorworks, then run install with the
same tag again (it runs only the hook). Replacing the folder fails on Windows
while a program has a file in it open or has its current directory in it.

<Plug-Ins> is the folder of plug-ins that this ${cmd} is installed in (it runs
as <Plug-Ins>/cli/bin/${cmd}), so install and uninstall always work on the
folder that holds the running cli. A ${cmd} outside such a folder (the
first-time script's, or one built by hand) uses the Plug-Ins folder of
${product} for this user:
~/Library/Application Support/Vectorworks/${year}/Plug-Ins on macOS and
%APPDATA%\Nemetschek\Vectorworks\${year}\Plug-Ins on Windows. To use another
folder, give it to the first-time script (--plugins-dir <Plug-Ins>), which
passes it to its ${cmd}; an installed ${cmd} refuses it. Install works in
vectorworks${year}-cli-<key> in the temporary folder of the user (one for each
folder of plug-ins), which must be on the same volume as <Plug-Ins>.

Install has no time limit on the network or the hook: stop it (Ctrl-C) or limit
it from the caller. Stopped while it downloads, it has changed only the work
folder. While it downloads the zip, it writes how much has arrived to the
standard error: one line rewritten in place on a terminal, otherwise a line
every 10 seconds, then "downloaded <size>".

Do not run install or uninstall at the same time as another install or
uninstall. Exit status: 0 success (including up_to_date and available), 1
failure, 2 wrong usage, 6 Vectorworks is running.
`)
}

func (c *installCmd) run(e *env) int {
	name, tag, ok := strings.Cut(c.Plugin, "@")
	if !ok {
		return deployFailed(e, c.Plugin, install.Usagef("%q has no tag: give NAME@TAG, such as cli@latest", c.Plugin))
	}
	// 記法の誤りは、場所を導出する前に使用方法の誤りとする（場所が不明な場合も終了コード 2）。
	if err := install.CheckRequest(name, tag); err != nil {
		return deployFailed(e, name, err)
	}
	// URL は空白を含まないため、値の中の空白で分割する（VW2026_REGISTRY に複数を記述できる）。空の
	// 値（空白のみを含む）は使用方法の誤りとする（--registry "$UNSET" のような取り違えを
	// 黙認しない）。空の引数と空の環境変数は区別できないため、いずれも拒否する（環境変数で取り消す
	// 場合は unset する）。
	var registries []string
	for _, value := range c.Registry {
		urls := strings.Fields(value)
		if len(urls) == 0 {
			return deployFailed(e, name, install.Usagef("the registry is empty: give a URL to --registry, or unset "+edition.EnvPrefix+"REGISTRY"))
		}
		registries = append(registries, urls...)
	}
	if err := install.CheckRegistries(registries); err != nil {
		return deployFailed(e, name, err)
	}
	options, err := deployOptions(e, c.PluginsDir)
	if err != nil {
		return deployFailed(e, name, err)
	}
	options.Registries = registries
	options.Target = install.Target()
	options.Live = c.Live
	result, err := install.Install(options, name, tag, c.Check)
	if err != nil {
		if errors.Is(err, install.ErrRunning) {
			return deployRunning(e, err, result)
		}
		return deployFailed(e, name, err)
	}
	return emit(e, result)
}

// pluginsDirFlag は、初回スクリプトのみが一時フォルダの CLI に渡す隠し指定（install と uninstall で
// 同一。help に表示せず、環境変数も持たない。インストールされた CLI は自身のインストール先の
// <Plug-Ins> を使用し、これを拒否する）。与えていない場合（nil）と空の値（使用方法の誤り）を
// 区別するため、ポインタで受け取る。
type pluginsDirFlag struct {
	PluginsDir *string `name:"plugins-dir" hidden:"" placeholder:"DIR" help:"Folder of plug-ins, for the first-time script only."`
}

// deployOptions は install / uninstall に渡す場所を env から導出する。<Plug-Ins> は、
// インストールされた CLI ならば自身のインストール先のフォルダ（install.PluginsDirOf）。フォルダの
// 外の CLI（初回スクリプトの一時フォルダのもの）ならば、初回スクリプトが渡した --plugins-dir、
// 無ければ既定の場所。インストールされた CLI に --plugins-dir を渡すことと、空の値は使用方法の誤り
// （インストールされた CLI が別の <Plug-Ins> を扱うと、実行中の cli と異なる場所の Vectorworks の
// ロックを参照してしまう）。
func deployOptions(e *env, given *string) (install.Options, error) {
	// 実行中の CLI の場所が不明であれば、インストールされた CLI か否かを決定できないため、
	// --plugins-dir が無ければ失敗とする（既定の場所へ移行しない）。--plugins-dir があれば、
	// 退避しないのみとする（差し替えが失敗すれば何も変わらない）。
	executable, exeErr := e.executable()
	own, installed := install.PluginsDirOf(executable)
	var pluginsDir string
	var err error
	switch {
	case given != nil && installed:
		return install.Options{}, install.Usagef("--plugins-dir is only for the first-time script; this "+edition.Command+" is "+
			"installed in %s and works on that folder", own)
	case given != nil && *given == "":
		return install.Options{}, install.Usagef("the folder of plug-ins is empty: give an absolute path to --plugins-dir")
	case given != nil:
		pluginsDir = *given
	case installed:
		pluginsDir = own
	case exeErr != nil:
		return install.Options{}, fmt.Errorf("cannot locate this "+edition.Command+", so the folder of plug-ins it is installed in "+
			"is unknown: %w", exeErr)
	default:
		if pluginsDir, err = e.pluginsDir(); err != nil {
			return install.Options{}, fmt.Errorf("cannot locate the folder of plug-ins: %w", err)
		}
	}
	work, err := e.workDir()
	if err != nil {
		return install.Options{}, fmt.Errorf("cannot locate the work folder: %w", err)
	}
	return install.Options{
		PluginsDir: pluginsDir,
		// <Work> は <Plug-Ins> ごとに区別する（install.WorkDirFor）。
		WorkDir:    install.WorkDirFor(work, pluginsDir),
		Executable: executable,
		Stderr:     e.stderr,
		Terminal:   isTerminal(e.stderr),
	}, nil
}

// isTerminal は、w が端末か否か。取得の進捗を同じ行に書き直すかを決定する
// （ログ・パイプ・/dev/null や NUL のような端末でない文字型のデバイスには 1 行ずつ追加する）。
// 端末か否かは OS に問い合わせる（terminal_*.go）。
func isTerminal(w io.Writer) bool {
	file, ok := w.(*os.File)
	return ok && terminal(file.Fd())
}

// deployRunning は、Vectorworks が実行中であり何もしなかったこと（ErrRunning）を標準エラーと
// 標準出力の JSON（result）に書き込み、終了コード 6 を返す。install.Install と
// install.Uninstall は、ErrRunning を返す場合は必ず結果も返す（いずれの箇所で判明しても同じ形式。
// Uninstall は最初の確認でのみ ErrRunning を返し、そこで結果を生成する）。
func deployRunning(e *env, err error, result any) int {
	fmt.Fprintf(e.stderr, edition.Command+": %v\n", err)
	emit(e, result)
	return exitRunning
}

// failedJSON は install / uninstall の失敗の出力（outcome が failed）。
func failedJSON(name string, err error) map[string]any {
	return map[string]any{"outcome": "failed", "name": name, "message": err.Error()}
}

// deployFailed は失敗を標準出力の JSON（message）と標準エラーに書き込み、終了コードを返す。
func deployFailed(e *env, name string, err error) int {
	fmt.Fprintf(e.stderr, edition.Command+": %v\n", err)
	emit(e, failedJSON(name, err))
	if install.IsUsage(err) {
		return exitUsage
	}
	return exitFailure
}
