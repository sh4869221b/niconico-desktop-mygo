param([string]$Exe, [string]$ExpectedTitle)
$ErrorActionPreference = 'Stop'
$oldAppData = $env:APPDATA
$oldLocalAppData = $env:LOCALAPPDATA
$smokeProfile = Join-Path $env:RUNNER_TEMP ("mygo-package-smoke-" + [Guid]::NewGuid())
New-Item -ItemType Directory $smokeProfile | Out-Null
$env:APPDATA = $smokeProfile
$env:LOCALAPPDATA = $smokeProfile
$app = $null
try {
  $app = Start-Process -FilePath $Exe -PassThru
  $elapsed = [Diagnostics.Stopwatch]::StartNew()
  do {
    Start-Sleep -Milliseconds 100
    $app.Refresh()
    if ($app.HasExited) { throw "The packaged application exited with code $($app.ExitCode)." }
  } until ($app.MainWindowTitle -ceq $ExpectedTitle -or $elapsed.Elapsed.TotalSeconds -ge 15)
  if ($app.MainWindowTitle -cne $ExpectedTitle) { throw 'The expected packaged application window did not open.' }
  Write-Output "Started the extracted application and verified its title: $($app.MainWindowTitle)"
  if (!$app.CloseMainWindow() -or !$app.WaitForExit(10000) -or $app.ExitCode -ne 0) {
    throw 'The packaged application did not close cleanly.'
  }
} finally {
  if ($null -ne $app) {
    if (!$app.HasExited) { $app.Kill(); $app.WaitForExit(5000) | Out-Null }
    $app.Dispose()
  }
  $env:APPDATA = $oldAppData
  $env:LOCALAPPDATA = $oldLocalAppData
}
