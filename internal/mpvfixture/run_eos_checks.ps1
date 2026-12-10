# Windows PowerShell 5.1+ or PowerShell 7. No installation or policy changes.
[CmdletBinding()]
param([Parameter(Mandatory=$true)][string]$Dll)
$ErrorActionPreference='Stop'
$root=$PSScriptRoot
$expected=@('MyGo-eos.exe','MyGo-eos-controls.zip','Test-EOS.ps1','README-ja.md','BUILD.json')
$seen=@{}
foreach ($line in [IO.File]::ReadAllLines((Join-Path $root 'SHA256SUMS.txt'))) {
    if ($line -notmatch '^([a-f0-9]{64})  ([A-Za-z0-9.-]+)$') { throw 'Malformed checksum manifest' }
    $digest=$Matches[1]; $name=$Matches[2]
    if ($name -notin $expected -or $seen.ContainsKey($name)) { throw 'Unexpected checksum manifest entry' }
    if ((Get-FileHash -LiteralPath (Join-Path $root $name) -Algorithm SHA256).Hash -ne $digest) { throw "Kit digest mismatch: $name" }
    $seen[$name]=$digest
}
if ($seen.Count -ne $expected.Count) { throw 'Incomplete checksum manifest' }
$dllPath=(Resolve-Path -LiteralPath $Dll).Path
if ([IO.Path]::GetFileName($dllPath) -ne 'libmpv-2.dll' -or (Get-FileHash -LiteralPath $dllPath -Algorithm SHA256).Hash -ne '94fb87247732c59915cd59808bc582e843a71c22214b7b6c1e5563aa8149cef4') { throw 'Expected the pinned official x64 LGPL DLL' }
$adapter=$null
foreach ($arm in 'control','rewind') {
    $si=New-Object Diagnostics.ProcessStartInfo
    $si.FileName=Join-Path $root 'MyGo-eos.exe'
    $si.WorkingDirectory=$root
    $si.Arguments="--libmpv-eos-fixture $arm"
    $si.UseShellExecute=$false
    $si.RedirectStandardOutput=$true
    $si.RedirectStandardError=$true
    $si.EnvironmentVariables['MYGO_LIBMPV_DLL']=$dllPath
    $p=[Diagnostics.Process]::Start($si)
    try {
        $output=$p.StandardOutput.ReadToEndAsync()
        $errors=$p.StandardError.ReadToEndAsync()
        if (-not $p.WaitForExit(40000)) {
            $p.Kill()
            [void]$p.WaitForExit(5000)
            throw "$arm exceeded its 40-second bound"
        }
        $r=$output.GetAwaiter().GetResult() | ConvertFrom-Json
        [void]$errors.GetAwaiter().GetResult()
        if ($r.Case -ne $arm -or $r.GPU.AssetSHA256 -ne $seen['MyGo-eos-controls.zip']) { throw 'Unexpected input receipt' }
        $endFile=$null
        if ($r.EndEvents -gt 0 -and $r.EndData) { $endFile=@{reason=$r.EndReason;error=$r.EndError} }
        [ordered]@{case=$arm;input_sha256=$r.GPU.AssetSHA256;exit=$p.ExitCode;stop=$r.Stop;
            gate=$r.PlaybackGate;eof_cursor=$r.EOFCursor;eof_known=$r.EOFKnown;eof=$r.EOF;
            end_file_events=$r.EndEvents;last_end_file=$endFile;closed_at_stop=$r.ClosedAtStop;engine_error=$r.EngineError;
            duration_ms=$r.DurationMS;player_pts_ms=$r.PositionMS;wasapi_clock=$r.WASAPIClockOK;
            audio_min_ms=$r.MinAudioMS;audio_max_ms=$r.MaxAudioMS;first_picture_to_terminal_ms=$r.FirstPictureToTerminalMS;
            native_gpu_and_overlay=$r.NativeGPUAndOverlay;selected=$r.GPU.Path.Selected.LUID;producer=$r.GPU.Path.Producer.LUID;
            consumer=$r.GPU.Path.Consumer.LUID;decoder=$r.Decoder;render_writes=$r.RenderWrites;overlay_draws=$r.OverlayBuilds;
            epochs=$r.Epochs;all_four_phases=$r.AllPhasesRendered;released=$r.Released} | ConvertTo-Json -Depth 8
        if ($arm -eq 'control') {
            if ($p.ExitCode -ne 0 -or $r.PlaybackGate -ne 'twelve-second-media-observed' -or -not $r.NativeGPUAndOverlay) { throw 'Normal control unqualified; stopping pair' }
            $adapter=$r.GPU.Path.Selected.LUID
        } else {
            if ($r.GPU.Path.Selected.LUID -ne $adapter -or -not $adapter) { throw 'Different adapter; pair unqualified' }
            if ($p.ExitCode -eq 3 -and $r.PlaybackGate -eq 'early-cursor-reproduced') { Write-Host 'Synthetic short EOF cursor reproduced.' }
            elseif ($p.ExitCode -eq 0 -and $r.PlaybackGate -eq 'twelve-second-media-observed') { Write-Host 'Short EOF cursor did not reproduce on this path.' }
            else { throw 'Rewind observation unqualified' }
        }
    } finally { $p.Dispose() }
}
