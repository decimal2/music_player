# Install a checkout or an extracted Windows release for the current user.
$ErrorActionPreference = 'Stop'
if ($env:OS -ne 'Windows_NT') { throw 'Run ./install.sh on Linux.' }

function Assert-Exit([string]$Message) {
    if ($LASTEXITCODE -ne 0) { throw "$Message (exit code $LASTEXITCODE)" }
}

$bin = Join-Path $env:LOCALAPPDATA 'Programs\music_player'
$venv = Join-Path $bin 'venv'
$dest = Join-Path $bin 'music_player.exe'
New-Item -Path $bin -ItemType Directory -Force | Out-Null
$stage = Join-Path $bin ("music_player.{0}.tmp.exe" -f [guid]::NewGuid())
try {
    if (Test-Path -LiteralPath (Join-Path $PSScriptRoot 'go.mod')) {
        if (-not (Get-Command go -CommandType Application -ErrorAction SilentlyContinue)) {
            throw 'Install Go 1.22+ to build the checkout, or download an extracted Windows release.'
        }
        Push-Location -LiteralPath $PSScriptRoot
        try {
            & go build -buildvcs=false -trimpath -o $stage ./cmd/music_player
            Assert-Exit 'Go build failed'
        } finally { Pop-Location }
    } else {
        Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'music_player.exe') -Destination $stage
    }
    # A release for a different architecture will fail before replacing a working copy.
    & $stage -help
    Assert-Exit 'Could not run the staged music_player.exe'

    if ($env:MUSIC_PLAYER_PYTHON) {
        & $env:MUSIC_PLAYER_PYTHON -c "from importlib.metadata import version; assert version('qqmusic-api-python') == '0.9.0'; import qqmusic_api"
        Assert-Exit 'Check MUSIC_PLAYER_PYTHON or unset it to install the private Python environment'
    } else {
        $python = Join-Path $venv 'Scripts\python.exe'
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
            & $launcher.Source @prefix -m venv $venv
            Assert-Exit 'Could not create the Python environment'
        }
        & $python -m pip install --disable-pip-version-check -r (Join-Path $PSScriptRoot 'internal\account\requirements.txt')
        Assert-Exit 'Could not install QR login dependencies; rerun the installer to retry'
    }
    if ([IO.File]::Exists($dest)) {
        # Keep the installed player intact when replacement fails (e.g. still running).
        $backup = "$stage.bak"
        [IO.File]::Replace($stage, $dest, $backup)
        Remove-Item -LiteralPath $backup -Force
    } else { [IO.File]::Move($stage, $dest) }
} finally {
    if (Test-Path -LiteralPath $stage) { Remove-Item -LiteralPath $stage -Force }
}

$userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
$parts = @($userPath -split ';' | Where-Object { $_ })
if ($parts -notcontains $bin) {
    [Environment]::SetEnvironmentVariable('Path', (($parts + $bin) -join ';'), 'User')
}
if (($env:Path -split ';') -notcontains $bin) { $env:Path = "$bin;$env:Path" }
Write-Output "Installed $dest"
Write-Output 'Run music_player.exe in PowerShell.'
