[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidateSet('native','mf')][string]$Backend,
    [string]$Dll
)
$ErrorActionPreference='Stop'
if ($env:OS -ne 'Windows_NT' -or -not [Environment]::Is64BitProcess) { throw 'Use 64-bit PowerShell on Windows.' }
$kit=$PSScriptRoot
$manifest=Get-Content -Raw -LiteralPath (Join-Path $kit 'BUILD.json') | ConvertFrom-Json
$exe=Join-Path $kit 'MyGo-GuestTimeline.exe'
if ($manifest.public_id -ne 'sm22327294' -or $manifest.stop_cursor_ms -ne 660000 -or
    $manifest.backend_build_tag -ne 'mygo_experiment_mpv' -or $manifest.source_sha -notmatch '^[0-9a-f]{40}$' -or
    (Get-FileHash -LiteralPath $exe -Algorithm SHA256).Hash -ne $manifest.exe_sha256) { throw 'Kit manifest or EXE mismatch.' }
$si=New-Object Diagnostics.ProcessStartInfo
$si.FileName=$exe
$si.Arguments="--libmpv-guest-eos $Backend"
$si.UseShellExecute=$false
$si.RedirectStandardOutput=$true
$si.RedirectStandardError=$true
$si.WorkingDirectory=$kit
foreach ($key in @($si.EnvironmentVariables.Keys)) {
    if ($key -like 'MYGO_*') { $si.EnvironmentVariables.Remove($key) }
}
if ($Backend -eq 'native') {
    if (-not $Dll) { throw 'Supply the separately verified official DLL with -Dll.' }
    $item=Get-Item -LiteralPath $Dll
    if ($item.Name -ne 'libmpv-2.dll' -or (Get-FileHash -LiteralPath $item.FullName -Algorithm SHA256).Hash -ne '94fb87247732c59915cd59808bc582e843a71c22214b7b6c1e5563aa8149cef4') { throw 'Pinned official libmpv DLL required.' }
    $si.EnvironmentVariables['MYGO_LIBMPV_DLL']=$item.FullName
}
$proc=New-Object Diagnostics.Process
$proc.StartInfo=$si
try {
    [void]$proc.Start()
    $out=$proc.StandardOutput.ReadToEndAsync()
    $discard=$proc.StandardError.BaseStream.CopyToAsync([IO.Stream]::Null)
    if (-not $proc.WaitForExit(740000)) {
        $proc.Kill()
        [void]$proc.WaitForExit(3000)
        throw 'Outer deadline. No valid completed receipt.'
    }
    if (-not $out.Wait(3000) -or -not $discard.Wait(3000) -or $out.Result.Length -gt 200000) { throw 'Incomplete or oversized receipt.' }
    $r=$out.Result | ConvertFrom-Json
    if ($null -eq $r -or $r.Backend -ne $Backend -or $r.Input -ne 'sm22327294') { throw 'Unexpected receipt.' }
    # Finite scalar report only. The operator decides whether to keep it locally.
    Write-Output $out.Result.Trim()
    exit $proc.ExitCode
} finally { $proc.Dispose() }
