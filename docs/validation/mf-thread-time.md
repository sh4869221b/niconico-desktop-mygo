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
