# Install a checkout or an extracted Windows release in place.
$ErrorActionPreference = 'Stop'
if ($env:OS -ne 'Windows_NT') { throw 'Run ./install.sh on Linux.' }

function Assert-Exit([string]$Message) {
    if ($LASTEXITCODE -ne 0) { throw "$Message (exit code $LASTEXITCODE)" }
}

$bin = $PSScriptRoot
if ($bin.Contains(';')) { throw 'Choose a directory without a semicolon so it can be added to PATH.' }
$dest = Join-Path $bin 'music_player.exe'
$pythonRoot = Join-Path $bin 'python-runtime'
$stage = $null
try {
    if (Test-Path -LiteralPath (Join-Path $bin 'go.mod')) {
        if (-not (Get-Command go -CommandType Application -ErrorAction SilentlyContinue)) {
            throw 'Install Go 1.22+ to build the checkout, or download an extracted Windows release.'
        }
        $stage = Join-Path $bin ("music_player.{0}.tmp.exe" -f [guid]::NewGuid())
        Push-Location -LiteralPath $bin
        try {
            & go build -buildvcs=false -trimpath -o $stage ./cmd/music_player
            Assert-Exit 'Go build failed'
        } finally { Pop-Location }
    }
    if (Test-Path -LiteralPath $pythonRoot) {
        $python = Join-Path $pythonRoot 'python.exe'
        & $python -I -B -c 'from qqmusic_api import Client, Credential'
        Assert-Exit 'The bundled Python runtime is incomplete. Extract the complete release again'
    } else {
        $pythonRoot = Join-Path $bin '.venv'
        $python = Join-Path $pythonRoot 'Scripts\python.exe'
        if (-not (Test-Path -LiteralPath $python)) {
            $launcher = Get-Command py -CommandType Application -ErrorAction SilentlyContinue
            $prefix = @('-3')
            if (-not $launcher) {
                $launcher = Get-Command python -CommandType Application -ErrorAction SilentlyContinue
                $prefix = @()
            }
            if (-not $launcher) { throw 'Install Python 3.10+ and run the installer again.' }
            & $launcher.Source @prefix -c 'import sys; sys.exit(sys.version_info < (3, 10))'
            Assert-Exit 'Python 3.10+ is required'
            & $launcher.Source @prefix -m venv $pythonRoot
            Assert-Exit 'Could not create the Python environment'
        }
        & $python -m pip install --no-cache-dir --disable-pip-version-check -r (Join-Path $bin 'internal\account\requirements.txt')
        Assert-Exit 'Could not install QR login dependencies; rerun the installer to retry'
    }

    if ($stage) {
        if ([IO.File]::Exists($dest)) {
            $backup = "$stage.bak"
            [IO.File]::Replace($stage, $dest, $backup)
            Remove-Item -LiteralPath $backup -Force
        } else { [IO.File]::Move($stage, $dest) }
    }
} finally {
    if ($stage -and (Test-Path -LiteralPath $stage)) { Remove-Item -LiteralPath $stage -Force }
}

# Native Go help is UTF-8. PowerShell 5.1 otherwise decodes a redirected
# native stream using the console OEM code page on many Chinese systems.
$info = New-Object Diagnostics.ProcessStartInfo
$info.FileName = $dest
$info.Arguments = '-help'
$info.UseShellExecute = $false
$info.RedirectStandardOutput = $true
$info.RedirectStandardError = $true
$info.StandardOutputEncoding = [Text.Encoding]::UTF8
$info.StandardErrorEncoding = [Text.Encoding]::UTF8
$process = [Diagnostics.Process]::Start($info)
try {
    $stdout = $process.StandardOutput.ReadToEndAsync()
    $stderr = $process.StandardError.ReadToEndAsync()
    $process.WaitForExit()
    $usage = ($stdout.Result + $stderr.Result).TrimEnd()
    if ($process.ExitCode -ne 0) { throw "Could not run music_player.exe: $usage" }
} finally { $process.Dispose() }

# Prefer this install over older copies while retaining unrelated PATH entries.
$oldBin = Join-Path $env:LOCALAPPDATA 'Programs\music_player'
function Get-PlayerPath([string]$ExistingPath) {
    $parts = @($ExistingPath -split ';' | Where-Object {
        $entry = [Environment]::ExpandEnvironmentVariables($_.Trim().Trim('"')).TrimEnd('\')
        $_ -and $entry -ne $bin.TrimEnd('\') -and $entry -ne $oldBin
    })
    return ((@($bin) + $parts) -join ';')
}
$userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
$newPath = Get-PlayerPath $userPath
if ($newPath -cne $userPath) {
    [Environment]::SetEnvironmentVariable('Path', $newPath, 'User')
}
$env:Path = Get-PlayerPath $env:Path
if ([Environment]::UserInteractive -and -not [Console]::IsOutputRedirected) {
    try { Clear-Host } catch {
        # Some PowerShell hosts cannot clear the screen.
    }
}
Write-Output $usage
Write-Output ''
Write-Output "Installed $dest"
Write-Output "Python environment: $pythonRoot"
Write-Output 'Run music_player.exe in PowerShell.'
