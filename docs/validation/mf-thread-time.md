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
