# Windows scenario for startup sign-in, manual recheck and stock MF

Use the already approved Windows user and existing MyGo sign-in profile. Exit other MyGo processes before starting. This test calls the production account-check handler twice and launches the ordinary native player through its production video entry point. It does not click the toolbar. The scenario supplies no credentials and does not open the login form.

Build the x64 diagnostic in the source directory, then run it from a new, writable directory on a local drive. The directory is for the report only.

```powershell
$env:CGO_ENABLED = '0'
$env:GOARCH = 'amd64'
go build -mod=readonly -tags 'mygo_mf_stage_diag mygo_mf_stage_recheck' -o MyGoRecheck.exe .
$exe = (Resolve-Path .\MyGoRecheck.exe).Path
$runDir = New-Item -ItemType Directory -Path .\mf-recheck-run01
Push-Location $runDir.FullName
try {
    Remove-Item Env:MYGO_MF_STAGE_REPORT -ErrorAction SilentlyContinue
    $env:MYGO_MF_RECHECK_SCENARIO = '1'
    & $exe
    $exitCode = $LASTEXITCODE
    Get-Content .\mygo-mf-recheck-scenario.json
    "Exit code $exitCode"
} finally {
    Remove-Item Env:MYGO_MF_RECHECK_SCENARIO -ErrorAction SilentlyContinue
    Pop-Location
}
```

Supply no command-line arguments. The only opt-in value is `1`; the target, output filename, quality and deadline are fixed. The report file is reserved exclusively and cannot overwrite an earlier report. No report or scenario is created without opt-in. Ordinary builds and builds with only the original stage tag do not contain the scenario.

No UI input is needed. The window remains visible. The scenario uses a scratch directory for application preferences, disables local watch-history recording and leaves normal window-state entries alone. It uses the same shared WebView2 profile with the same account checks and playback authorization as a normal run. Service-side activity associated with viewing follows the ordinary service behavior. Scratch settings are removed on graceful exit. A process stopped by the watchdog may leave its scratch directory under the usual temporary directory. The scenario forces its own danmaku display, list and follow settings and leaves Windows preferences untouched.

Exit 0 with `completed` means startup and manual checks both applied authenticated results, the fixed video so41178183 ran on the High stock MF path, and the stage measurement qualified through 3:30 at decoded 1920×1080. Confirm `stage_measurement.present_intervals` and the geometry flags before comparing against previous reports. The default diagnostic window size may differ from a previously saved player geometry. The measurement uses application Present and media position. It has no measurement of physical display output, audio or physical toolbar activation.

Other receipts distinguish startup versus manual check, login required, observed account HTTP 403, unavailable profile, first-picture timeout, request failure, early closure and ineligible measurement. Generic failures give no evidence of an access denial. Exit 2 means invalid opt-in or arguments. Exit 3 means local output or cleanup failed. An independent four-minute watchdog closes the receipt and exits with 124 even if the UI stops dispatching. If a report had already closed, 124 means the process did not exit gracefully before the cutoff. The receipt contains only diagnostic phase, outcome, times and the bounded stage measurement.
