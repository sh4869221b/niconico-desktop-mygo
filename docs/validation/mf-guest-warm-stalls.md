# One long, unforced MF guest measurement

The two earlier eligible `sm22327294` runs had no gaps of at least 100 ms between media positions 138 and 240 seconds. Both had a slow UI interval before the first picture. This diagnostic collects one longer interval on the same primary scenario. The ordinary detail view and Play handler select the standard MF backend. No scheduling or playback changes are part of this test.

## Run once from the exact verification SHA

Use Windows x64 and the same 60 Hz display, scaling, hardware and foreground client rectangle. Leave the OS motion setting as it is. Keep the window visible and foreground. The isolated guest profile uses High selection, default volume, danmaku displayed, comment list and follow enabled, and history off. The admitted video size for this scenario is 640×480. Do not seek, pause, change quality, resize, refocus or change the comment settings during the trial. The trial uses one new ephemeral guest session.

```powershell
go build -mod=readonly -trimpath -tags mygo_compare_native_ui,mygo_mf_stall_observer -ldflags=-H=windowsgui -o mygo-mf-stall.exe .
if ($LASTEXITCODE) { throw 'observer build failed' }
$env:MYGO_COMPARE_NATIVE_UI = '1'
$run = Join-Path $env:TEMP ('mygo-mf-long-' + [guid]::NewGuid())
$p = Start-Process -FilePath .\mygo-mf-stall.exe -ArgumentList "--diagnostic-guest-play sm22327294 --diagnostic-run-dir `"$run`"" -PassThru
if (!$p.WaitForExit(1020000)) {
    $p.Kill()
    $p.WaitForExit()
    throw 'guest run exceeded its watchdog'
}
if ($p.ExitCode -ne 0) { throw 'guest application failed' }
```

Use a clean PowerShell environment. Backend overrides, uncapped pacing and alternate diagnostic modes are rejected. The normal app loop has a 16-minute watchdog. The external timeout bounds a blocked app process separately. The stage report is written after the application loop returns. The observer uses the frame poll, application clock and buffering state the UI and MF already use.

## Read the report

Startup ends at the existing first-picture presentation callback. Lead-in then runs to the first confirmed media position at or past 120 seconds. The measured phase ends at the first confirmed position at or past 720 seconds. Phase cutovers later than 250 ms past their targets, incomplete player scope, or missing evidence near a phase edge make the long classification inconclusive. Calls and gaps spanning cutovers are excluded from stage joins. An ordinary seek in any phase disqualifies the no-seek run.

- **Stage timing.** Counts, maxima and four fixed bins (<16, 16–<50, 50–<100 and ≥100 ms) summarize native stages and UI, overlay and target-window DXGI completion gaps. Writer bins partition attempts with paired S_OK key acquisition/release. Any dropped interval or unresolved in-flight call disqualifies stage attribution. Each phase caps the stage, writer and clock interval lists at 96 entries apiece. Aggregate counters continue after the caps.
- **Buffering.** Separate bounded episodes show the first and last view that observed buffering and the surrounding possible range. The observed span and possible span are both totals over the sampled episodes. Short transitions between views may be absent. A long gap touching a confirmed or possible buffering range is withheld from sole-stage attribution. A complete run can contain buffering. The per-phase buffer list has 96 slots and an explicit overflow counter.
- **Frame clock.** The observer counts fresh steady MF ticks and compares their candidate PTS with the existing confirmed media position only when the view sampled it within 50 ms before that same tick call, with no active sampled buffering. It reports the compared/unknown denominators and separate behind/ahead distributions. These are media-clock differences at the tick boundary. A PTS 100 ms behind does not independently establish late screen presentation, skipped frames, or an audio clock problem.
- **Danmaku.** Fixed one-second counters cover the first 1,024 wall seconds after Play. Minute summaries show app work counts for installed comment batches/rows, examined and activated cues, scene labels and lane rebuilds. Each retained long gap can include two-second buckets around its start and end. Buckets can overlap. They reflect installed data and scene work, including any lane re-priming, so labels may repeat across views. They do not establish that the user saw those comments. No comment text, author, source URL, cookie or media is recorded.

A stage signature requires one qualifying ≥100 ms stage wholly inside a warm Present-success gap, no sampled buffering overlap and complete evidence. MF, danmaku view work and comment installation signatures additionally require an overlapping native-view gap. Gaps without a unique qualifying stage remain `unknown`. If no warm gap occurs, none is eligible for attribution, or the long interval is incomplete, treat the original hitch as uncharacterized. Startup gaps remain separate. A stage signature describes the observed boundary for that event. This trial does not establish a recurring cause or any playback improvement.

Keep the local receipts and profile on the test host. Share only aggregate counts, maxima, stage names and the eligibility result.
