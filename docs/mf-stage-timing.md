# Stock MF timing after removal of periodic sign-in checks

Base is PR #133 head `a13db46fd67640bb949c107342378ba8abc64267`. Build Windows x64 from this diagnostics branch with ordinary Go setup:

```powershell
$env:CGO_ENABLED = '0'
$env:GOARCH = 'amd64'
go build -mod=readonly -tags mygo_mf_stage_diag -o MyGoStage.exe .
$env:MYGO_MF_STAGE_REPORT = Join-Path $PWD 'mf-stage-run01.json'
Start-Process .\MyGoStage.exe -Wait
Remove-Item Env:MYGO_MF_STAGE_REPORT
```

Use a new local report path for each process. In the ordinary signed-in UI, play so41178183 from the beginning, High, stock native player, danmaku/list/follow on. Match the actual client and display configuration from the earlier run. Keep one player visible and its size unchanged. Avoid seek, resume from saved progress, pause, quality changes and manual authentication checks. Play through 3:31 and close the player to write the report, then exit. Check `complete`, 1920×1080 from successful MF native size queries, view dimensions in DIPs, and the three comment flags. An empty report, unsupported renderer, early close or mismatched configuration is ineligible. Keep the report local and share aggregate numbers only.

Intervals count consecutive successful DXGI Present returns on the player renderer, including successful deferred presents. The first return inside the 10–210 s window is the denominator baseline. Startup and the crossing interval are excluded. The 118–122 s subset requires both ends in that media-clock range. Compare earlier 10–210 s spike counts only on matching conditions and where the earlier report used the same successful-return boundary. The ≥100 ms count and max are exact, p95/p99 are upper bounds from 0.25 ms bins with an overflow bucket bounded by the observed max. Media position is sampled on the existing UI frame via the confirmed stream clock. Carry the entry/exit samples and sample count with comparisons.

Writer and reader keyed-mutex durations, MF poll/transfer, view, comment work, renderer draw, token take and Present share Go's monotonic time base. Waiting state is separate from MF buffering notifications. The bounded record retains overlapping stages for the 16 largest gaps, with explicit context completeness and a count of omitted outliers. Call spans nest. An overlap reports elapsed call time, not its root cause. Zero buffering observations do not prove the data supply was uninterrupted. Physical display, actual audio timing, GPU completion and OS thread scheduling are outside this measurement. No new polling, auth checks or frame captures.
