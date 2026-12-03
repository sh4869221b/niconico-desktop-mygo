# Native Media Foundation real playback comparison

The diagnostic extends the generated player-window branch at
`2459a32312ee182fd2aff08aebe05c938b6dae72`. Its short generated 1080p30 pair
showed better application Present p99 with slightly higher CPU and memory.
It had zero ≥100 ms gaps in either arm and insufficient GPU samples. The
signed-in 1080p baseline previously showed 20–22 ≥100 ms application Present
intervals during media time 2:00–12:00. The real comparison measures whether
the GPU owner path reduces those intervals while still supplying video frames.

## Short pair first

Use an already approved, signed-in Windows x64 MyGo profile. Close other
MyGo processes. In the ordinary app, before the test, save native playback
and **High**, leave audio unmuted, and enable danmaku, the comment list and
comment follow. If Windows reduces motion, show danmaku with MyGo's normal
setting. Keep the same monitor, mode, DPI, zoom, visible foreground player
size and layout for both arms. Leave playback controls and OS settings alone
during the runs. Ordinary profile, authentication, visibility, playback,
service permissions and UI settings continue to apply.

Build both arms into the same GUI executable. There is no setting, launch
effect or new backend in the build without the diagnostic Go tag. Close the
normal app before launching either arm. Use separate fresh local directories
for each pair and put the EXE in an approved local location.

~~~powershell
go build -mod=readonly -tags mygo_mfgpudiag -ldflags "-H windowsgui" -o MyGo-mf-gpu-real.exe .
if ($LASTEXITCODE) { throw 'diagnostic build failed' }
$shortDir = Join-Path $env:TEMP ('mygo-gpu-short-' + [guid]::NewGuid())
$null = New-Item -ItemType Directory -Path $shortDir
& .\docs\validation\mf-gpu-real.ps1 -Exe .\MyGo-mf-gpu-real.exe -OutputDirectory $shortDir -Phase short
~~~

The runner starts the normal GUI twice, serially, and never enters account
details or clicks controls. The explicit application startup form is
`--diagnostic-mf-gpu-play baseline|gpu short|warm <new absolute drive path ending in .json>`.
It opens the fixed public detail `so41178183`, awaits the normal login and
detail checks, and calls the ordinary detail Play handler once. It uses
v0.4.5's persisted High and checks both native MF video size and the
UI's acquired picture for actual 1920×1080. The eligible GPU arm takes only
the already authorized, existing loopback HLS relay. Rejections and unsupported
GPU cases do not fall back to a different measurement path. The ordinary
player's first-frame gate and normal failure UI remain in use.

Both short arms must reach the first picture, draw stable measured
geometry, confirm media 0:08–0:28 without a seek, and close through the
ordinary window path. This takes about a minute of playback plus startup.
Confirm that the JSON report has matching render geometry, refresh rate,
danmaku/list/follow state and installed counts and comparable frame coverage.
A second arm does not start if the first fails its individual gates. An
unmatched short pair leaves the long test pending.

## One warm pair

After the short gate passes, use the same build and setup for one warm pair.

~~~powershell
$warmDir = Join-Path $env:TEMP ('mygo-gpu-warm-' + [guid]::NewGuid())
$null = New-Item -ItemType Directory -Path $warmDir
& .\docs\validation\mf-gpu-real.ps1 -Exe .\MyGo-mf-gpu-real.exe -OutputDirectory $warmDir -Phase warm
~~~

The runner starts baseline first. Each arm runs from the beginning and
measures only MF's confirmed **2:00–12:00** media positions. Expect about
24 minutes of playback total. The receipt carries startup time separately
from the measured interval. Both observed clock boundaries must be within
one second of their prescribed points. Hide, focus loss, local pause, seek,
quality replacement, comment state changes, invalid/changing geometry and
early termination leave the arm unqualified. Receipt files are exclusively
created and written once after regular exit. The runner does not kill a
hung process, alter settings or launch its partner after the watchdog
expires.

## Reading the result

- Require actual 1080p and stable matching clipped video and viewport
  rectangles, comment panel/list rectangles, danmaku canvas dimensions,
  framebuffer, scaling and reduced motion. Refresh rate is sampled at the
  start and end of each interval. Use one visible monitor throughout.
  Equal comment counts confirm the setup used, without verifying the
  exact content of all comments. Adaptive rendition identity, codecs,
  bitrate and FPS are not independently fingerprinted.
- The transfer counts must agree within 5%, and the GPU arm must privately
  adopt at least 95% of its MF transfers. Two window-edge events account
  for minor count skew. Report each denominator, including successful and
  unsuccessful Present attempts, and the GPU copies, adoptions and drops.
  A successful Present indicates application submission acceptance. It can
  carry an unchanged picture. The stage histograms use bounded memory,
  0.25 ms upper bounds through 511.75 ms, and exact maxima and ≥100 ms
  counts. Overflow or a rewound transfer PTS disqualifies the result.
- Compare the visible app's Present/UI/danmaku intervals and MF transfer
  count/call cost. Direct MF buffering START/END counts are separate from
  views sampling the existing Buffering state. A zero count means no such
  callback or state was observed. If buffering is observed in either warm
  interval, report it separately and leave stage attribution unknown.
  Overlapping intervals are not additive.
  [Microsoft Media Engine event definitions](https://learn.microsoft.com/en-us/windows/win32/api/mfmediaengine/ne-mfmediaengine-mf_media_engine_event)
- Resource statistics are for the application process, from samples
  wholly inside the timing receipt. CPU is mean logical cores and memory
  is sampler peak working set. Each GPU engine type needs the same exact
  physical engine set, at least ten complete PID-scoped samples and
  fifteen seconds of coverage **in each arm**. The receipt gives sample
  counts and mean/maximum of the busiest matched engine per timestamp.
  Missing or unmatched data are unknown. Hardware MF/D3D11 device flags
  do not identify the active video decoder.
- Treat a warm baseline with fewer than five ≥100 ms gaps as an
  inconclusive reproduction. Consider one confirmation in reverse order
  (`-Order gpu-first`) only when the baseline reproduces and the GPU arm
  halves those gaps, Present p99 is within 2 ms of baseline or better,
  frame coverage qualifies and buffering does not confound the pair.
  Flag a CPU increase above 0.10 logical cores or peak working set above
  baseline by 64 MiB as a trade-off. These are predeclared diagnostics
  criteria. Physical presentation, audible continuity, A/V synchronization,
  the production fix and the cause of a natural gap are outside these
  measurements.

The diagnostics retain aggregate numerics and fixed reason labels locally.
They collect no cookies, session values, URLs, comment text, media, images,
audio, window titles, raw GPU identities or user data. The app still
performs its ordinary authorized playback and profile operations.
