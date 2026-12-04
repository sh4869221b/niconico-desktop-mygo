# Paced Windows renderer CPU time

This opt-in observer uses the published v0.4.5 playback path. It starts after
the renderer has imported a shared video texture. Keep one regular native
player window open, with normal pacing, 1080p, stable bounds and danmaku
settings. Uncapped mode uses a submission goroutine and is excluded. MyGo
already locks its UI goroutine to the starting OS thread. This adds no lock,
priority change, polling thread, capture, or retry.

The native-output fixture uses QueryPerformanceCounter and its frequency.
This observer uses the same Windows counter and brackets GetThreadTimes
with QPC. Each sample checks the thread ID on both sides. A delta also
requires matching creation time and monotonic counters. IDs and creation
times stay in memory. The successful-Present interval includes computation
and wait on the existing UI thread, which may also dispatch unrelated work.
PresentCPU covers the submitting call, including the existing no-wait
fallback if used. Two sampling sequences per attempt add QPC calls, two
thread-ID calls and GetThreadTimes per sequence. MaxSampleTicks includes
wall time around each sequence, including any preemption. QPC boundaries
are probe-adjacent rather than exact OS event timestamps.

The report keeps the first 32 successful-return gaps of at least 100 ms
plus total and omitted counts. An invalid CPU comparison is null. CPU
counters are in 100 ns units, with OS accounting granularity. Wall time
minus charged CPU time is only an estimate. It does not separate runnable
time, OS waits, locks, driver/GPU waits or physical display. This build
does not share an epoch with a previous-process recording.

Run the generated CPU and sleep controls before one approved regular
native-playback run. Close the player normally to write one fresh receipt.
Keep startup and warm interpretation separate. If startup fills the cap,
the receipt does not qualify as warm evidence.

```powershell
go test -mod=readonly -tags mygo_mf_threadtime -run '^TestThreadTime' -v github.com/egoist/mygo/internal/gpu/d3d11
go build -mod=readonly -tags mygo_mf_threadtime -ldflags="-H windowsgui" -o MyGo-threadtime.exe .
$env:MYGO_MF_THREADTIME_REPORT = Join-Path $env:TEMP ("mygo-thread-" + [guid]::NewGuid() + ".json")
Start-Process .\MyGo-threadtime.exe
```

Open the known 1080p video with normal MyGo controls and keep the same
window size, display and danmaku. A credible row needs non-null deltas and
sample cost small relative to the interval. Compare whole-gap CPU and
Present CPU alongside the QPC intervals. A single low CPU gap does not
identify why the thread was off CPU. A zero-gap report gives no new cause
evidence. The file contains numeric timings and counts only.

## Confirm the playback conditions

Before Play, use the normal **高画質** selector. In the player check that
**弾幕を表示** and **コメント一覧** are enabled and that **追従を停止**
is offered, which indicates follow is currently on. Check that comments
actually move over the video, including on systems with reduced motion.
Keep the player on the same monitor, at the same refresh rate and Windows
display scaling, and keep its window position, size and maximized state
fixed. Where exact bounds are needed, use the existing comparison geometry
receipt from the [earlier diagnostic](https://github.com/sh4869221b/niconico-desktop-mygo/blob/436988531311d1492e2cb6a7f14dbf6b5e25d1f3/docs/validation/mf-gpu-real.md) separately. It measures the framebuffer,
clipped picture, viewport and comment list in the paint callbacks. Neither a
window-size setting nor the quality label establishes decoded size.

If the resolution needs qualification before the full run, use a short
ordinary playback with a fresh receipt, then close normally. After normal
close, require `DecodedSize: [1920, 1080]` in the local
thread-time receipt. This field comes from the existing successful
Media Foundation GetNativeVideoSize query for a transferred frame that the
renderer acquired. If observed dimensions change or a sampled shared frame
has no valid native size, `DecodedSize` is null. `DecodedEvidence` keeps
first/last observed dimensions and missing/change flags. This check uses
the decoded frame's native-size query, independently of quality selection
and layout, and does not request an extra Media Foundation call.

## Login watch phase comparison

Use this same diagnostic executable in two fresh, serial processes with
the same normal profile, display, visible window, High, decoded 1080p,
danmaku, list and follow. Keep startup-to-Play timing comparable and use
fresh distinct paths for both receipts in each arm. Set
`MYGO_MF_LOGIN_REPORT` to a new local JSON path in addition to
`MYGO_MF_THREADTIME_REPORT`. Set `MYGO_MF_LOGIN_PHASE_SECONDS` to
`0` in the first arm and `25` in the second. The initial account check
still starts normally. From watcher start, the first periodic tick is
approximately 60 or 85 seconds, respectively. Subsequent intervals stay
60 seconds and a busy tick is still skipped. Close normally to write the
receipts. No change to ordinary profile access or check frequency is needed.

Join rows by ID within a receipt. The stages are numeric:

| Stage | Boundary |
| --- | --- |
| 1–4 | Periodic tick, UI dispatch entry, dispatch return, skipped tick |
| 5–7 | Check start, Cookie request start, Cookie request return |
| 8–9 | Account HTTP start, request processing return |
| 10–12 | UI apply entry, UI apply return, stale result discarded |
| 13–15 | Initial or manual check, watcher start, UI apply queued |

Cookie boundaries bracket the existing worker-side call, including queue
and completion time. The entire interval cannot be attributed to UI thread
execution. HTTP return includes response handling. The log is capped at
256 events with a dropped count. The only data are numeric timestamps,
stage IDs, run-local check IDs, phase and counts. The two reports share
the process QPC axis. Check that their frequencies match before joining.

Check the first tick against watcher start. Then compare the next three
qualifying expected ticks and nearby Present gaps. A repeatable shift of
about 25 seconds with the periodic markers supports an association.
A fixed video position with shifted ticks weakens it. Distinguish gaps
overlapping UI dispatch, the Cookie round trip, HTTP, or UI apply from
gaps outside all these phases. Keep gaps close to multiple markers
ambiguous. An absent marker, dropped events, invalid decoded size, or a
failure to reproduce limits the conclusion. Timing overlap cannot
establish that WebView2 or OS scheduling caused the stall.

## Native playback deferral A/B

Use a fresh process from the same executable per arm, with login and thread
receipts enabled, phase 0, and `MYGO_MF_LOGIN_DEFER=0` or `1`.
Keep the signed-in profile and ordinary High, confirmed 1080p, foreground
window, danmaku/list/follow and launch-to-Play timing matched. Run serially
for at least three periodic ticks while playing. Then pause explicitly
long enough for one check to complete, and close normally. Stage 16 marks
a blocked periodic tick. Stage 17 marks a coalesced check starting on the
first retained tick's ID. All expected periodic ticks should still appear;
no periodic Cookie/HTTP work should start for a deferred tick before
pause. Compare periodic-gap counts separately from other gaps. Keep
results unknown if ticks/gaps fail to reproduce in the control, the
receipts drop events, or geometry, playback, or decoded size differs.

Native startup, including queued Play and first-picture preparation,
and active playback including buffering keep the check pending. A paused,
ended, failed or closed player allows catch-up. MyGo arbitrates one logical
playback window, and queued native replacements are checked before
catch-up. Catch-up waits 500 ms after playback becomes eligible, then rechecks state on the UI queue. Periodic ticks cannot bypass the wait. A queued quality switch also blocks catch-up. An ordinary
explicit account check can service the single pending refresh. There is
no forced refresh during a long playback, so passive account status can
age until a pause, end, or explicit check. Streaming authorization keeps
its normal validation path. App shutdown discards pending work. Failures
use the ordinary check behavior and future periodic ticks.

A check admitted just before Play or resume can finish during playback.
An already-dispatched WebView2 cookie request cannot be reliably withdrawn;
the candidate avoids delaying Play and leaves that work to finish normally.
Check the report for such crossings. This comparison tests whether
deferring the periodic work removes its associated gaps; it does not
identify the blocking component inside the Cookie round trip.
