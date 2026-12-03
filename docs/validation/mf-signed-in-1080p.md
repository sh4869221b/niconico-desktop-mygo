# Signed-in MF playback at 1080p

Use the Windows x64 diagnostic build on the same Windows account as the usual MyGo app. Close other MyGo instances first. The diagnostic build opens the normal MyGo profile with its existing login and display preferences. The account check uses MyGo's existing on-screen login status. Diagnostic code does not access or copy cookies or sessions.

```powershell
go build -mod=readonly -trimpath -tags mygo_compare_native_ui,mygo_mf_stall_observer -ldflags=-H=windowsgui -o mygo-mf-signed-in.exe .
if ($LASTEXITCODE) { throw 'observer build failed' }

$env:MYGO_COMPARE_NATIVE_UI = '1'
$env:MYGO_MF_SIGNED_IN_REPORT = Join-Path $env:TEMP ('mygo-mf-1080p-' + [guid]::NewGuid() + '.json')
Start-Process -FilePath .\mygo-mf-signed-in.exe
```

Once MyGo shows **ログイン済み**, open one official candidate in the usual **独自プレーヤー** and select **配信画質 → 高画質** near the start. This menu selects the highest pair the service permits. Start before playback position 2:00. Leave the same player foreground with danmaku, the comment list and follow enabled. Leave it playing through 12:00 without seeking, pausing, resizing, switching quality or opening another player. The selection that starts measurement may restore the app's existing early playback position during initialization.

When the player first shows a decoded picture, the recorder verifies its actual pixel dimensions. The 1080p run requires exactly 1920×1080 and the same dimensions through the window. The first confirmed positions at or after 2:00 and 12:00 delimit the warm interval. An ordinary seek from the selected attempt onward, a replacement attempt or player, scope loss, or changed video dimensions makes the run ineligible. A candidate shorter than 12 minutes, early end or missing warm evidence also makes the run ineligible.

The file is reserved on launch and contains one JSON report after measurement ends. Playback continues normally. The report uses the existing bounded stage measurements and keeps up to four warm Present-gap contexts. A qualifying gap is at least 100 ms between successful Present returns. These describe app and backend boundaries. The report records pixel dimensions, monotonic times, sampled media position and anonymous stage/count data. It contains no video ID, title, URL, comment text, account or authentication data, or captured media. Keep it local and share only the aggregate fields. A valid run with zero qualifying gaps leaves the natural hitch uncharacterized.

On `diagnostics/backend-mf-priority-flight-v044`, use the [priority context rules](mf-priority-flight.md) to interpret the retained windows and renderer evidence.

Two official candidates announced as publicly viewable first episodes by Dwango:

- **ぼっち・ざ・ろっく！ #1「転がるぼっち」** (`so41178183`), 23:40. [Official watch page](https://www.nicovideo.jp/watch/so41178183), [official duration metadata](https://ext.nicovideo.jp/api/getthumbinfo/so41178183).
- **薬屋のひとりごと 第1話「猫猫」** (`so42904900`), 22:50. [Official watch page](https://www.nicovideo.jp/watch/so42904900), [official duration metadata](https://ext.nicovideo.jp/api/getthumbinfo/so42904900).

Confirm current availability and the actual dimensions in the signed-in MyGo player. [Dwango release](https://prtimes.jp/main/html/rd/p/000000880.000056982.html).

## Optional Play at startup

The `diagnostics/backend-mf-signed-in-startup-v044` branch also accepts one explicit diagnostic Play request. Use it only through the host's approved app-launch workflow. If that workflow requires an app-specific approval, confirm that it covers the rebuilt diagnostic executable and the Play launch arguments before starting. A window or input approval can be separate. If approval is missing or unclear, the local user can use the manual Play and High steps above.

Use the same Windows account, regular signed-in profile and saved **独自プレーヤー** setting. Use a fresh report path and the environment above. Replace that launch command with this single launch:

```powershell
Start-Process -FilePath .\mygo-mf-signed-in.exe -ArgumentList '--diagnostic-signed-in-play','so41178183'
```

The app opens the regular detail view. After the window is ready, the detail has loaded and the normal login check confirms sign-in, it dispatches the same Play handler as the detail button. Only that request starts in the standard High mode, in the ordinary visible player window. Other titles, guest mode and playback overrides are outside this startup option. Failure to meet the normal preconditions or start a player attempt within 45 seconds ends the diagnostic with a reason in the local report. The app makes one Play request and has the same 1920×1080 decoded-size requirement and 2:00–12:00 measurement window.
