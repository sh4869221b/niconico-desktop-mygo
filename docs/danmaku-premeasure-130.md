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
