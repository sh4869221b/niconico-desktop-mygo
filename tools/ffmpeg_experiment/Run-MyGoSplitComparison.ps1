[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)][string]$FFmpeg,
    [Parameter(Mandatory = $true)][string]$FixtureDir,
    [uint32]$Adapter,
    [ValidateSet('nv12', 'bgra')][string]$Pixels = 'nv12',
    [switch]$Cpu,
    [switch]$SimulatedAudio,
    [switch]$Lifecycle,
    [ValidateSet('Comparison', 'AVSyncShort', 'AVSyncLong', 'SeekBoundary', 'SeekMid')][string]$Plan = 'Comparison',
    [ValidateSet('Both', 'Joint', 'Split')][string]$Transport = 'Both',
    [switch]$SplitFirst,
    [switch]$OffsetOnly,
    [switch]$TrimBeforeReadback,
    [switch]$CertifiedVideoSeek,
    [switch]$FailCertifiedRange,
    [switch]$ExpectFullPrefix
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
if (-not $Cpu -and -not $PSBoundParameters.ContainsKey('Adapter')) {
    throw 'Pass a DXGI -Adapter ordinal, or use -Cpu for the software control.'
}
if ($Plan -like 'AVSync*' -and ($Lifecycle -or $Pixels -ne 'nv12')) {
    throw 'A/V plans use NV12 and include lifecycle checks appropriate to the plan.'
}
if ($CertifiedVideoSeek -and ($Transport -ne 'Split' -or $Plan -notlike 'Seek*')) {
    throw 'Select -Transport Split with -Plan SeekMid or SeekBoundary.'
}
if ($FailCertifiedRange -and -not $CertifiedVideoSeek) { throw 'Range rejection needs a certified seek test.' }
if ($CertifiedVideoSeek -and -not $Cpu) { $TrimBeforeReadback = $true }
if ($TrimBeforeReadback -and $Cpu) { throw 'Trim-before-readback needs D3D11VA.' }
if (-not [System.IO.Path]::IsPathFullyQualified($FFmpeg)) {
    throw 'Pass the absolute path to the installed ffmpeg.exe, alongside ffprobe.exe.'
}
$Executable = (Get-Item -LiteralPath $FFmpeg).FullName
$Media = (Get-Item -LiteralPath $FixtureDir).FullName
$TestExe = Join-Path $PSScriptRoot 'mygo-ffmpeg-gpu-fixture.test.exe'
$Manifest = Join-Path $PSScriptRoot 'SHA256SUMS.txt'
$Probe = if ($Plan -like 'AVSync*' -and -not $SimulatedAudio) {
    Join-Path $PSScriptRoot 'mygo-process-tone.exe'
}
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
    MYGO_FFMPEG_FIXTURE_AUDIO_PROBE = $Probe
    MYGO_FFMPEG_FIXTURE_TRIM_BEFORE_READBACK = $(if ($TrimBeforeReadback) { '1' } else { $null })
    MYGO_FFMPEG_FIXTURE_CERTIFIED_VIDEO_SEEK = $(if ($CertifiedVideoSeek) { '1' } else { $null })
    MYGO_FFMPEG_FIXTURE_CERTIFIED_RANGE_FAILURE = $(if ($FailCertifiedRange) { '1' } else { $null })
    MYGO_FFMPEG_FIXTURE_CERTIFIED_EXPECT_FULL = $(if ($ExpectFullPrefix) { '1' } else { $null })
    MYGO_FFMPEG_FIXTURE_AUDIO_PIPE = $null
    MYGO_FFMPEG_FIXTURE_MODE = $null
}
$Previous = @{}
foreach ($Key in $Settings.Keys) {
    $Previous[$Key] = [Environment]::GetEnvironmentVariable($Key, 'Process')
}
function Run-Fixture([string]$Mode) {
    [Environment]::SetEnvironmentVariable('MYGO_FFMPEG_FIXTURE_MODE', $Mode, 'Process')
    $Timeout = if ($Plan -eq 'AVSyncLong') { '250s' } else { '100s' }
    & $TestExe '-test.run=^TestFFmpegPlaybackFixture$' '-test.v' "-test.timeout=$Timeout"
    if ($LASTEXITCODE -ne 0) { throw "MyGo fixture failed in $Mode (exit $LASTEXITCODE)." }
}

try {
    foreach ($Key in $Settings.Keys) {
        [Environment]::SetEnvironmentVariable($Key, $Settings[$Key], 'Process')
    }
    $Pipes = if ($Transport -ne 'Both') { @($Transport) } elseif ($SplitFirst) { @('Split', 'Joint') } else { @('Joint', 'Split') }
    $Sets = switch ($Plan) {
        'AVSyncShort' { @('', 'offset') }
        'AVSyncLong' { @('long', 'long-offset') }
        'SeekBoundary' { @('long', 'long-offset') }
        'SeekMid' { @('long', 'long-offset') }
        default { @('offset') }
    }
    if ($OffsetOnly) { $Sets = @($Sets | Where-Object { $_ -like '*offset' }) }
    if ($Plan -like 'AVSync*' -and -not $SimulatedAudio -and -not (Test-Path -LiteralPath $Probe -PathType Leaf)) {
        throw 'Process-scoped audio probe missing. A/V synchronization is unverified.'
    }
    foreach ($Set in $Sets) {
        [Environment]::SetEnvironmentVariable('MYGO_FFMPEG_FIXTURE_SET', $Set, 'Process')
        foreach ($Pipe in $Pipes) {
            $PipeSetting = if ($Pipe -eq 'Split') { 'split' }
            [Environment]::SetEnvironmentVariable('MYGO_FFMPEG_FIXTURE_AUDIO_PIPE', $PipeSetting, 'Process')
            Write-Output "plan=$Plan set='$Set' pipe=$Pipe"
            if ($Plan -eq 'Comparison') {
                Run-Fixture 'measure'
            } elseif ($Plan -eq 'SeekBoundary') {
                Run-Fixture 'boundary-seek'
            } elseif ($Plan -eq 'SeekMid') {
                if ($Cpu) { Run-Fixture 'transport-seek' } else { Run-Fixture 'gpu-seek' }
            } elseif ($SimulatedAudio) {
                Run-Fixture 'present-only'
            } else {
                Run-Fixture 'avsync'
            }
        }
    }
    if ($Lifecycle -and $Transport -ne 'Joint') {
        [Environment]::SetEnvironmentVariable('MYGO_FFMPEG_FIXTURE_AUDIO_PIPE', 'split', 'Process')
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
