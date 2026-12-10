[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)][ValidatePattern('^(sm|nm|so)?[0-9]{1,20}$')][string]$VideoId,
    [Parameter(Mandatory = $true)][string]$FFmpeg,
    [ValidateSet('economy', 'high')][string]$Quality = 'economy',
    [uint32]$Adapter,
    [switch]$Cpu,
    [switch]$Reverse,
    [string]$LocalFixtureDir
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $false
if (-not $Cpu -and -not $PSBoundParameters.ContainsKey('Adapter')) {
    throw 'Select a DXGI -Adapter or explicitly request the -Cpu control.'
}
if (-not [System.IO.Path]::IsPathFullyQualified($FFmpeg)) {
    throw 'Pass the absolute path to the installed ffmpeg.exe, with ffprobe.exe in the same folder.'
}
$File = Get-Item -LiteralPath $FFmpeg -ErrorAction SilentlyContinue
if ($null -eq $File -or $File.PSIsContainer) { throw 'The selected FFmpeg executable is unavailable.' }
$Executable = $File.FullName
$TestExe = Join-Path $PSScriptRoot 'mygo-guest-fixture.test.exe'
foreach ($Line in Get-Content -LiteralPath (Join-Path $PSScriptRoot 'SHA256SUMS.txt')) {
    if ($Line -notmatch '^([A-Fa-f0-9]{64})  ([A-Za-z0-9_.-]+)$') { throw 'Invalid fixture checksum list.' }
    $Actual = (Get-FileHash -Algorithm SHA256 -LiteralPath (Join-Path $PSScriptRoot $Matches[2])).Hash
    if ($Actual -ne $Matches[1]) { throw "Fixture checksum mismatch: $($Matches[2])" }
}

$Media = if ($LocalFixtureDir) { (Get-Item -LiteralPath $LocalFixtureDir).FullName }
$ProfileDir = Join-Path ([System.IO.Path]::GetTempPath()) ("mygo-guest-" + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $ProfileDir | Out-Null
$Settings = @{
    APPDATA = $ProfileDir
    LOCALAPPDATA = $ProfileDir
    MYGO_GUEST_VIDEO_ID = $VideoId
    MYGO_GUEST_LOCAL_CONTROL = $(if ($Media) { '1' } else { $null })
    MYGO_FFMPEG_FIXTURE_EXECUTABLE = $null
    MYGO_FFMPEG_FIXTURE_DIR = $Media
    MYGO_FFMPEG_FIXTURE_SET = $null
    MYGO_FFMPEG_FIXTURE_QUALITY = $Quality
    MYGO_FFMPEG_FIXTURE_PIXELS = $null
    MYGO_FFMPEG_FIXTURE_GPU_ADAPTER = $null
    MYGO_FFMPEG_FIXTURE_GPU_PROOF = $null
    MYGO_FFMPEG_FIXTURE_TRACE = $null
    MYGO_FFMPEG_FIXTURE_AUDIO_CLOCK = $null
    MYGO_FFMPEG_FIXTURE_AUDIO_PIPE = $null
    MYGO_FFMPEG_FIXTURE_MODE = $null
}
$Previous = @{}
foreach ($Key in $Settings.Keys) { $Previous[$Key] = [Environment]::GetEnvironmentVariable($Key, 'Process') }
function Set-GuestEnv([string]$Key, [AllowNull()][string]$Value) {
    [Environment]::SetEnvironmentVariable($Key, $Value, 'Process')
}

try {
    foreach ($Key in $Settings.Keys) { Set-GuestEnv $Key $Settings[$Key] }
    $Arms = if ($Reverse) { @('Split', 'Joint', 'MF') } else { @('MF', 'Joint', 'Split') }
    $Reference = $null
    $Failures = [System.Collections.Generic.List[string]]::new()
    foreach ($Arm in $Arms) {
        $UsingFFmpeg = $Arm -ne 'MF'
        Set-GuestEnv 'MYGO_FFMPEG_FIXTURE_EXECUTABLE' $(if ($UsingFFmpeg) { $Executable })
        Set-GuestEnv 'MYGO_FFMPEG_FIXTURE_PIXELS' $(if ($UsingFFmpeg) { 'nv12' })
        Set-GuestEnv 'MYGO_FFMPEG_FIXTURE_GPU_ADAPTER' $(if ($UsingFFmpeg -and -not $Cpu) { [string]$Adapter })
        Set-GuestEnv 'MYGO_FFMPEG_FIXTURE_AUDIO_CLOCK' $(if ($UsingFFmpeg -and $Media) { 'simulated' })
        Set-GuestEnv 'MYGO_FFMPEG_FIXTURE_AUDIO_PIPE' $(if ($Arm -eq 'Split') { 'split' })
        Set-GuestEnv 'MYGO_FFMPEG_FIXTURE_SET' $(if (-not $UsingFFmpeg -and $Media) { 'silent' })
        Write-Output "arm=$Arm quality=$Quality local_control=$([bool]$Media)"
        $Raw = @(& $TestExe '-test.run=^TestGuestBackendFixture$' '-test.v' '-test.timeout=150s' 2>&1)
        $Result = $LASTEXITCODE
        $Profile = $null
        foreach ($Line in $Raw) {
            if ([string]$Line -match '\bstage=(guest-[a-z-]+(?: [A-Za-z0-9=_.-]+)+|cleanup-confirmed ffmpeg_children=\d+ relays_closed=\d+)$') {
                $Summary = $Matches[1]
                Write-Output "stage=$Summary"
                if ($Summary -match '^guest-profile track=([0-9a-f]{16}|local-control) width=(\d+) height=(\d+) duration_ms=(\d+)$') {
                    $Profile = @{ Format = "$($Matches[1])/$($Matches[2])/$($Matches[3])"; Duration = [int]$Matches[4] }
                }
            } elseif ([string]$Line -match '\bstage=(render-path render_path=[a-z0-9-]+ renderer_input=[a-z0-9-]+)') {
                Write-Output "stage=$($Matches[1])"
            }
        }
        if ($Result -ne 0 -or $null -eq $Profile) {
            Write-Output "arm=$Arm outcome=incomplete exit=$Result"
            $Failures.Add($Arm)
            continue
        }
        if ($null -eq $Reference) {
            $Reference = $Profile
        } elseif ($Profile.Format -ne $Reference.Format -or [Math]::Abs($Profile.Duration - $Reference.Duration) -gt 150) {
            Write-Output "arm=$Arm outcome=profile-mismatch"
            $Failures.Add($Arm)
        }
    }
    if ($Failures.Count) { throw ('Guest comparison incomplete for ' + ($Failures -join ', ') + '. Check the aggregate stage results.') }
} finally {
    foreach ($Key in $Previous.Keys) { Set-GuestEnv $Key $Previous[$Key] }
    Remove-Item -LiteralPath $ProfileDir -Recurse -Force
}
