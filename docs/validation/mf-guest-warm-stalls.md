# One long, unforced MF guest measurement

The two earlier eligible `sm22327294` runs had no gaps of at least 100 ms between media positions 138 and 240 seconds. Both had a slow UI interval before the first picture. The diagnostic accepts `sm22327294` and the separate public guest scenario `sm22519437`. Use one selected video for the run. Both use the ordinary detail view and Play handler, the standard MF backend, and the same timing and eligibility checks.

## Run once from the exact verification SHA

Use Windows x64 and the same 60 Hz display, scaling, hardware and foreground client rectangle. Leave the OS motion setting as it is. Keep the window visible and foreground. The isolated guest profile uses High selection, default volume, danmaku displayed, comment list and follow enabled, and history off. Both scenarios require an actual video size of 640×480. Do not seek, pause, change quality, resize, refocus or change the comment settings during the trial. The trial uses one new ephemeral guest session.

```powershell
go build -mod=readonly -trimpath -tags mygo_compare_native_ui,mygo_mf_stall_observer -ldflags=-H=windowsgui -o mygo-mf-stall.exe .
if ($LASTEXITCODE) { throw 'observer build failed' }
$env:MYGO_COMPARE_NATIVE_UI = '1'
$env:MYGO_MF_STALL_CONTEXT = '1'
$run = Join-Path $env:TEMP ('mygo-mf-long-' + [guid]::NewGuid())
$p = Start-Process -FilePath .\mygo-mf-stall.exe -ArgumentList "--diagnostic-guest-play sm22519437 --diagnostic-run-dir `"$run`"" -PassThru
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

## Opt in to short context around warm Present gaps

This recorder is available on the `diagnostics/backend-mf-warm-flight-v044` branch, based on the public v0.4.4 tag (`992d9b6baeba9bc6eb2e04b7d8fe576c9a3365ab`, MyGo v0.11.1). The guest command above opts in with `MYGO_MF_STALL_CONTEXT=1`. An unset variable uses the original long-run summary. The ordinary build has no recorder. The guest build excludes the fixture injection tag. No playback calls, extra MF polls, display capture, or OS changes are needed.

Only consecutive successful `Present` returns for the selected MF player's renderer can trigger a window. The trigger stays at 100 ms. Both endpoints must belong to the existing 120–720 s warm phase. Up to four windows are kept, each covering the gap plus 250 ms of recorder history on either side. A 1,024-row rolling ring discards old events until triggered. Each window has its own fixed 1,024-row cap. Saturation, a pending stage crossing the post-context cutoff, missing phase edges, and out-of-order Present returns can prevent classification. See `omitted_windows`, `untracked_span_starts` and per-window `problems`. A gap near a phase edge can appear in the summary without classifiable context.

`measurement.warm_120_to_720.warm_present_context` in the local `stall.json` contains the windows and their recorded stages. Compare these fields:

- `start_ns` and `end_ns` are the original call boundaries on the recorder's monotonic clock. `recorded_ns` orders insertions across the renderer and UI threads. Use original call times to compare durations. A row whose call started before the context can appear if it completed within the retained window.
- Polls retain the HRESULT, including S_FALSE. Writer rows retain resource identity and acquire, transfer, and release boundaries with their results. Use the same resource ordinal to align a writer with a renderer keyed-mutex read when both are present. This is no proof of video-frame identity or the time the screen changed.
- Playback rows carry the existing app clock sample and sampled buffering flag. Overlay, danmaku and comment-install rows record stage boundaries and counts. Counts carry no comment content or author. Absence of a buffering sample cannot exclude buffering between views. Playback samples do not measure the audio device.
- A natural signature requires complete context, stage brackets on both sides, and one qualifying measured stage wholly inside the gap. MF and comment work also require a containing native-view call. Competing work, sampled buffering, and missing evidence leave the signature `unknown`. If there is no qualifying gap, report zero triggers for that run and leave the original symptom uncharacterized.

Event entry points write to preallocated memory. A bounded copy preserves a completed window after its trailing interval. `max_record_bookkeeping_ns` includes ring insertions and this copy. Existing stage reports carry their recorder cost separately. JSON is serialized after the app loop has returned. Leave the detailed report and ephemeral profile on the measurement host and share only aggregates.

## Generated-media positive and unforced controls

On an approved Windows x64 host with FFmpeg, run the existing standalone test variant in separate processes. It generates its own A/V file. For this case the recorder opens after a usable picture and confirmed position. There is no seek or resize. The positive control inserts one 200 ms delay after a successful MF transfer and before releasing the shared writer key. The unforced control takes the same path without the delay.

```powershell
go test -mod=readonly -tags mygo_mf_stall_observer,mygo_mf_stall_fixture -c -o mygo-mf-flight-fixture.test.exe .
if ($LASTEXITCODE) { throw 'fixture build failed' }
$env:MYGO_MF_STALL_CASE = 'warm-flight'
foreach ($trial in @('observe', 'inject')) {
    $env:MYGO_MF_STALL_TRIAL = $trial
    $env:MYGO_MF_STALL_REPORT = Join-Path $env:TEMP ('mygo-mf-' + $trial + '-' + [guid]::NewGuid() + '.json')
    & .\mygo-mf-flight-fixture.test.exe -test.run '^TestMFStallOrdinaryPlayer$' -test.v
    if ($LASTEXITCODE) { throw ('fixture failed: ' + $trial) }
}
```

The positive control must report exactly one `injected-writer-post-transfer` context containing the marked hold. The unforced control must have zero injection signatures. Incidental stalls in the unforced control remain independently measurable. A missing or ambiguous control window is inconclusive and does not qualify the guest run for attribution. Run the single no-seek guest trial only after both controls pass. The synthetic Linux tests separately cover zero triggers across 12 simulated minutes, an exact 200 ms injection, missing context, occlusion status, unconfirmed buffering, competing stages, and cap exhaustion.
