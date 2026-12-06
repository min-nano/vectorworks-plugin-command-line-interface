# The first-time script for Windows (docs/plugin/install-and-update.md). It only fetches the CLI
# of the release that it came from and runs "vw2026 install cli@<the tag of the release>" (or
# "uninstall cli"); the steps, the Path, and the decisions belong to install and to the hooks of
# cli. The tag is that of the release the script came from; for another tag, fetch the script of
# that tag. It runs on Windows PowerShell 5.1.
#
# This file is a template: the release writes its tag and the edition into it to make
# get-vw2026.ps1 and get-vw2025.ps1 (docs/plugin/editions.md). The one of 2025 takes out vw2025.exe
# and installs or uninstalls the cli of Vectorworks 2025.
#
# This file is ASCII only, and the release uploads it without the BOM. Invoke-RestMethod in
# Windows PowerShell 5.1 decodes a body without a charset (a release asset) as ISO-8859-1, so a
# BOM or any non-ASCII text would reach Invoke-Expression garbled.
#
#   irm https://github.com/min-nano/vectorworks-plugin-command-line-interface/releases/latest/download/get-vw2026.ps1 | iex
#   irm .../releases/download/<tag>/get-vw2026.ps1 | iex
#   & ([scriptblock]::Create((irm .../get-vw2026.ps1))) --plugins-dir <Plug-Ins>
#   & ([scriptblock]::Create((irm .../releases/download/<tag>/get-vw2026.ps1))) uninstall
#
# The arguments come in $args: under Invoke-Expression a param block of the script is not
# bound. Invoke-Expression runs the text in the scope of the caller, so there $args is the
# caller's: use "| iex" only from the prompt, without arguments, and use the script block form
# (which takes the arguments) from inside a script or a function. The body runs in a script block
# so that its variables and $ErrorActionPreference stay out of the session of the user. It does
# not call exit, which under Invoke-Expression closes the PowerShell of the user: the exit code of
# install or uninstall is left in $LASTEXITCODE, and a failure before the CLI runs stops the script
# with an exception.
& {
	# $LASTEXITCODE is set like a native command would set it, for the caller to read.
	[Diagnostics.CodeAnalysis.SuppressMessageAttribute('PSAvoidGlobalVars', '')]
	param([string[]] $Arguments)

	$ErrorActionPreference = 'Stop'
	# The progress bar of Windows PowerShell 5.1 slows the download down a lot.
	$ProgressPreference = 'SilentlyContinue'
	$repo = 'https://github.com/min-nano/vectorworks-plugin-command-line-interface'

	# The release replaces the tag with its own when it publishes the script
	# (docs/plugin/build-and-release.md). The script of any release installs and uninstalls the cli
	# of that release.
	# The release writes the edition (2026 or 2025) too. It decides the names of the command, the
	# environment variables, and the asset.
	$tag = '@VW_TAG@'
	$year = '@VW_YEAR@'
	if ($year -cnotmatch '^(2025|2026)$') {
		throw "get-vw: this script is not the one a release published; use $repo/releases/latest/download/get-vw2026.ps1"
	}
	$command = 'vw' + $year
	$name = 'get-' + $command
	# Only the characters of a tag (docs/registry.md), as it goes into the URL; this also refuses
	# the script of the repository, which no release has replaced.
	if ($tag -cnotmatch '^[A-Za-z0-9][A-Za-z0-9._-]*$') {
		throw "${name}: this script is not the one a release published; use $repo/releases/latest/download/$name.ps1"
	}

	# The only positional argument is uninstall (or uninstall cli), and the only flag is
	# --plugins-dir (or --plugins-dir=<dir>). There is no --registry: install looks the name up in the
	# default registry first, which has cli, so no other registry is used; uninstall reads no
	# registry. The flag goes after the command of the CLI wherever it is written (vw2026 takes no
	# flag before the command).
	$uninstall = $false
	$positional = 0
	$skip = $false
	$flags = @(foreach ($arg in $Arguments) {
			if ($skip) {
				$skip = $false
				$arg
				continue
			}
			if ($arg -ceq '--plugins-dir' -or $arg.StartsWith('--plugins-dir=', [StringComparison]::Ordinal)) {
				$skip = ($arg -ceq '--plugins-dir')
				$arg
				continue
			}
			if ($arg.StartsWith('-')) {
				throw "${name}: unknown flag: $arg (this script takes only --plugins-dir)"
			}
			$positional++
			if ($positional -eq 1 -and $arg -ceq 'uninstall') {
				$uninstall = $true
				continue
			}
			# "uninstall cli" is the same (the form of "vw2026 uninstall cli").
			if ($positional -eq 2 -and $uninstall -and $arg -ceq 'cli') {
				continue
			}
			throw "${name}: unexpected argument: $arg (this script installs cli@$tag; for another tag, use $repo/releases/download/<tag>/$name.ps1)"
		})
	if ($uninstall) {
		$argv = @('uninstall', 'cli') + $flags
	}
	else {
		$argv = @('install', "cli@$tag") + $flags
	}

	# The target is windows-x64 (Vectorworks runs as x64 on Windows on ARM too). The URL has the
	# shape of the rules of cli in the default registry; the script does not read the manifest. The
	# asset of 2026 is cli-windows-x64.zip, and that of 2025 is cli-vw2025-windows-x64.zip.
	if ($year -ceq '2026') {
		$asset = 'cli-windows-x64.zip'
	}
	else {
		$asset = 'cli-' + $command + '-windows-x64.zip'
	}
	$url = "$repo/releases/download/$tag/$asset"

	# Windows PowerShell 5.1 may not use TLS 1.2 by default.
	[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
	$temp = Join-Path ([IO.Path]::GetTempPath()) ($name + '-' + [Guid]::NewGuid().ToString('N'))
	[void] (New-Item -ItemType Directory -Path $temp)
	# Set here, so that the cleanup below does not see a $process of the caller's session.
	$process = $null
	try {
		$zip = Join-Path $temp 'cli.zip'
		[Console]::Error.WriteLine("${name}: downloading $url")
		# Retry a failure that may pass on its own, as curl --retry 3 does in get-vw.sh: no response,
		# 408, 429 or 5xx, up to 3 more times, 1, 2 and 4 seconds apart. Other failures stop at once.
		for ($attempt = 0; ; $attempt++) {
			try {
				Invoke-WebRequest -UseBasicParsing -Uri $url -OutFile $zip
				break
			}
			catch {
				$status = $null
				if ($_.Exception.Response) {
					$status = [int] $_.Exception.Response.StatusCode
				}
				$transient = ($null -eq $status) -or $status -eq 408 -or $status -eq 429 -or $status -ge 500
				if ($attempt -ge 3 -or -not $transient) {
					throw
				}
				[Console]::Error.WriteLine("${name}: retrying $url ($($_.Exception.Message))")
				Start-Sleep -Seconds ([int] [math]::Pow(2, $attempt))
			}
		}
		# Take out the CLI only.
		Add-Type -AssemblyName System.IO.Compression.FileSystem
		$exe = Join-Path $temp ($command + '.exe')
		$archive = [IO.Compression.ZipFile]::OpenRead($zip)
		try {
			$entry = $archive.GetEntry('bin/' + $command + '.exe')
			if (-not $entry) {
				throw "${name}: no bin/$command.exe in $url"
			}
			[IO.Compression.ZipFileExtensions]::ExtractToFile($entry, $exe)
		}
		finally {
			$archive.Dispose()
		}

		# Windows PowerShell 5.1 quotes the arguments of a native command its own way: it drops an
		# empty argument, and in a value with a space a trailing \ escapes the closing quote. So the
		# command line is built here by the rules of CommandLineToArgvW. The standard output of the
		# CLI (one line of JSON in UTF-8) is passed on; the standard error goes to the console.
		$quoted = foreach ($arg in $argv) {
			if ($arg.Length -gt 0 -and $arg -notmatch '[\s"]') {
				$arg
				continue
			}
			$escaped = [regex]::Replace($arg, '(\\*)"', { param($match) $match.Groups[1].Value * 2 + '\"' })
			'"' + [regex]::Replace($escaped, '(\\+)$', { param($match) $match.Groups[1].Value * 2 }) + '"'
		}
		$info = [Diagnostics.ProcessStartInfo]::new($exe)
		$info.Arguments = $quoted -join ' '
		$info.UseShellExecute = $false
		# The install flags of the user's environment are not passed on (this script installs
		# cli@<tag> from the default registry only, and takes neither --check nor a registry). They
		# are removed from the child's environment only, not from the session.
		[void] $info.EnvironmentVariables.Remove('VW' + $year + '_INSTALL_CHECK')
		[void] $info.EnvironmentVariables.Remove('VW' + $year + '_REGISTRY')
		$info.RedirectStandardOutput = $true
		$info.StandardOutputEncoding = [Text.UTF8Encoding]::new($false)
		$process = [Diagnostics.Process]::Start($info)
		$output = $process.StandardOutput.ReadToEnd()
		$process.WaitForExit()
		# The exit code of install or uninstall is left in $LASTEXITCODE (as for a native command).
		$global:LASTEXITCODE = $process.ExitCode
		if ($output) {
			$output.TrimEnd("`r", "`n")
		}
		if ($LASTEXITCODE -eq 6) {
			[Console]::Error.WriteLine($name + ': Vectorworks is running. Quit Vectorworks and run this script again.')
		}
	}
	finally {
		# Windows refuses to delete the executable of the CLI for a short while after its process
		# has exited, even once the handle of the process is closed, so once the CLI has run and
		# exited the removal is tried again for up to 5 seconds. A CLI that is still running (the
		# script was stopped) keeps its executable, so it is not waited for. A failure to remove the
		# temporary folder does not hide the outcome of the CLI; it is only reported.
		$attempts = 1
		if ($process) {
			if ($process.HasExited) {
				$attempts = 50
			}
			$process.Dispose()
		}
		for ($attempt = 0; $attempt -lt $attempts -and (Test-Path -LiteralPath $temp); $attempt++) {
			if ($attempt -gt 0) {
				Start-Sleep -Milliseconds 100
			}
			Remove-Item -LiteralPath $temp -Recurse -Force -ErrorAction SilentlyContinue
		}
		if (Test-Path -LiteralPath $temp) {
			[Console]::Error.WriteLine("${name}: could not remove $temp")
		}
	}
} @($args | ForEach-Object { [string] $_ })
