[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)][string]$FFmpeg,
    [Parameter(Mandatory = $true)][string]$FixtureDir,
    [uint32]$Adapter,
    [ValidateSet('nv12', 'bgra')][string]$Pixels = 'nv12',
    [switch]$Cpu,
    [switch]$SimulatedAudio,
    [switch]$Lifecycle
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
if (-not $Cpu -and -not $PSBoundParameters.ContainsKey('Adapter')) {
    throw 'Pass a DXGI -Adapter ordinal, or use -Cpu for the software control.'
}
if (-not [System.IO.Path]::IsPathRooted($FFmpeg)) {
    throw 'Pass the absolute path to the installed ffmpeg.exe, alongside ffprobe.exe.'
}
$Executable = (Get-Item -LiteralPath $FFmpeg).FullName
$Media = (Get-Item -LiteralPath $FixtureDir).FullName
$TestExe = Join-Path $PSScriptRoot 'mygo-ffmpeg-gpu-fixture.test.exe'
$Manifest = Join-Path $PSScriptRoot 'SHA256SUMS.txt'
foreach ($Line in Get-Content -LiteralPath $Manifest) {
    if ($Line -notmatch '^([A-Fa-f0-9]{64})  ([A-Za-z0-9_.-]+)$') { throw 'Invalid fixture checksum list.' }
    $Actual = (Get-FileHash -Algorithm SHA256 -LiteralPath (Join-Path $PSScriptRoot $Matches[2])).Hash
    if ($Actual -ne $Matches[1]) { throw "Fixture checksum mismatch: $($Matches[2])" }
}

$ProfileDir = Join-Path ([System.IO.Path]::GetTempPath()) ("mygo-split-audio-" + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $ProfileDir | Out-Null
$Settings = @{
    APPDATA = $ProfileDir
    LOCALAPPDATA = $ProfileDir
    MYGO_FFMPEG_FIXTURE_EXECUTABLE = $Executable
    MYGO_FFMPEG_FIXTURE_DIR = $Media
    MYGO_FFMPEG_FIXTURE_SET = 'offset'
    MYGO_FFMPEG_FIXTURE_QUALITY = 'high'
    MYGO_FFMPEG_FIXTURE_PIXELS = $Pixels
    MYGO_FFMPEG_FIXTURE_GPU_ADAPTER = $(if ($Cpu) { $null } else { [string]$Adapter })
    MYGO_FFMPEG_FIXTURE_GPU_PROOF = $null
    MYGO_FFMPEG_FIXTURE_TRACE = '1'
    MYGO_FFMPEG_FIXTURE_AUDIO_CLOCK = $(if ($SimulatedAudio) { 'simulated' } else { $null })
    MYGO_FFMPEG_FIXTURE_AUDIO_PIPE = $null
    MYGO_FFMPEG_FIXTURE_MODE = $null
}
$Previous = @{}
foreach ($Key in $Settings.Keys) {
    $Previous[$Key] = [Environment]::GetEnvironmentVariable($Key, 'Process')
}
function Run-Fixture([string]$Mode) {
    [Environment]::SetEnvironmentVariable('MYGO_FFMPEG_FIXTURE_MODE', $Mode, 'Process')
    & $TestExe '-test.run=^TestFFmpegPlaybackFixture$' '-test.v' '-test.timeout=100s'
    if ($LASTEXITCODE -ne 0) { throw "MyGo fixture failed in $Mode (exit $LASTEXITCODE)." }
}

try {
    foreach ($Key in $Settings.Keys) {
        [Environment]::SetEnvironmentVariable($Key, $Settings[$Key], 'Process')
    }
    Run-Fixture 'measure'
    [Environment]::SetEnvironmentVariable('MYGO_FFMPEG_FIXTURE_AUDIO_PIPE', 'split', 'Process')
    Run-Fixture 'measure'
    if ($Lifecycle) {
        if ($Cpu) { Run-Fixture 'transport-seek' } else { Run-Fixture 'gpu-seek' }
        Run-Fixture 'transport-quality'
        Run-Fixture 'end'
    }
} finally {
    foreach ($Key in $Previous.Keys) {
        [Environment]::SetEnvironmentVariable($Key, $Previous[$Key], 'Process')
    }
    Remove-Item -LiteralPath $ProfileDir -Recurse -Force
}
