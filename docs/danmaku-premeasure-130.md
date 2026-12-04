# Issue #130 — comment measurement A/B

Build a single Windows x64 diagnostic binary with
`go build -mod=readonly -tags "mygo_mf_stage_diag mygo_danmaku_prewarm" -o MyGo130.exe .`.
Use `MYGO_DANMAKU_PREWARM=0` for control and `1` for candidate, in separate process launches.
Follow [the stock MF report procedure](mf-stage-timing.md), with a fresh
local `MYGO_MF_STAGE_REPORT` output path each time. Match the video, exact
decoded resolution, client bounds, DPI, display refresh, comment settings
and starting position. Use the same dense segment and a separate normal
segment in both arms. Use a reversed pair if the first pair shows a meaningful
difference. The MF report covers 10–210 seconds and its separate 118–122
second subset. Treat the opening separately.

The candidate measures the next 2.5 seconds on the existing UI paint pass,
after the normal overlay is built. It checks a 350 µs budget before starting
each new measurement and caps each paint frame at 4 misses, 128 examined cues,
and 64 speculative entries. A single noninterruptible toolkit shaping call
may overrun the time budget. The candidate changes neither the display cursor
nor lane assignment. `comment_prewarm` and foreground `text_measure_miss`
are separate timings. Keep CPU/GPU/working set, first picture latency and MF
buffering distinct from Present p95/p99, max and count of intervals ≥100 ms.
Record them under equivalent sampling windows. A Linux synthetic burst is
not evidence of Windows playback improvement or reduced GPU drawing work.

Synthetic parity and cap tests:
`go test -tags mygo_danmaku_prewarm -run TestDanmakuPrewarm .`
Cold opening and burst:
`go test -tags mygo_danmaku_prewarm -run '^$' -bench BenchmarkDanmakuColdBurst -benchtime=5x .`

## Unattended application scenario

Use [the isolated recheck scenario](mf-recheck-scenario.md) and its fixed
public video on the approved existing session. Add `mygo_danmaku_prewarm`
to its two build tags. Use one binary, set `MYGO_DANMAKU_PREWARM=0` or `1`
before launch, and run serially with a fresh local working directory per arm.
Check `completed`, the `prewarm` flag, actual 1080p, geometry and comment
flags before comparing. Do not supply a separate stage report variable.
The four-minute watchdog and local settings isolation still apply.

The numeric receipt contains 21 fixed ten-second windows. Use 0–10 s as
opening and keep the legacy 10–210 s aggregate. For a later dense comparison,
choose the window with most comment admissions in the control, among windows
10–210 s with adequate Present samples and zero replay frames. Use that same
window in the candidate and compare its admissions and actual geometry to
check matching. For a normal window use a nonzero control window near the
median admissions under the same conditions. Report foreground measurement
counts (including maximum per view), premeasurements and Present results in
each. Counts describe the application view; an admission is a newly eligible
cue entering the active overlay, before clipping, and rebuild/replay
admissions are excluded. Cross-window Present intervals are excluded from
these bins; the existing warm aggregate retains them. Binned Present metrics
start at the first confirmed media sample and exclude earlier startup. Use
sample counts and the first confirmed position and elapsed timestamps (from recorder creation) to interpret the opening; no
benefit is assumed for the first simultaneous burst. CPU/GPU/memory and
first-picture wall latency require separate matched measurements.
