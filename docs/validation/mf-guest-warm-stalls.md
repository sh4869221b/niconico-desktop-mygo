# Unforced MF guest measurement

The measurement uses the ordinary detail view and its production Play handler. The pinned application base is `992d9b6baeba9bc6eb2e04b7d8fe576c9a3365ab`. This branch reuses the guest dispatch from `30f440dad20ed03c76e4434405137633d0dc1783` and the MF stages from `1942fcea4893c9690d5b29e0672d74ec9708610c`. The measurement stays on the standard MF backend. The application build excludes the generated-media fixture's stall callback.

## Run two independent observations

Build from the exact branch SHA on an authorized Windows x64 host. Keep the same 60 Hz display, display scaling, foreground client rectangle and hardware across the two runs. Leave the player visible and foreground. Avoid resizing, seeking, changing quality, altering comments or engaging other workloads during the run. Keep the OS motion setting as it is and check the receipt's recorded setting matches across runs. The new guest directories fix the native player, High selection, default volume, danmaku displayed, comment list and follow enabled, and history off. The known admitted video dimensions for this fixture are 640×480. Each process uses an ephemeral guest session and a distinct empty profile.

```powershell
go build -mod=readonly -trimpath -tags mygo_compare_native_ui,mygo_mf_stall_observer -ldflags=-H=windowsgui -o mygo-mf-stall.exe .
if ($LASTEXITCODE) { throw 'observer build failed' }
$env:MYGO_COMPARE_NATIVE_UI = '1'
foreach ($i in 1,2) {
    $run = Join-Path $env:TEMP ('mygo-mf-guest-' + [guid]::NewGuid())
    $p = Start-Process -FilePath .\mygo-mf-stall.exe -ArgumentList "--diagnostic-guest-play sm22327294 --diagnostic-run-dir `"$run`"" -PassThru
    if (!$p.WaitForExit(420000)) {
        $p.Kill()
        $p.WaitForExit()
        throw 'guest run exceeded the observation deadline'
    }
    if ($p.ExitCode -ne 0) { throw 'guest application failed' }
}
```

Use a clean PowerShell environment. A backend override, uncapped pacing, generated mode, or geometry-path override is rejected. The report is written only after the ordinary application loop returns. Its timing uses the position the view already reads. No new playback polls are scheduled. The existing ready and termination receipts remain separate from the stage report.

## Evidence and decision

The startup phase ends at the existing first-picture presentation callback. The lead-in is separate. The target phase opens at the first confirmed application position at or beyond 138 seconds and closes at the first confirmed position at or beyond 240 seconds. Calls that cross a phase boundary are counted separately and excluded from joins. The nominal cutovers must be observed within 250 ms of their target. Gaps straddling either cutover are excluded.

`stall.json` contains call and completion-gap maxima and bins (<16, 16–<50, 50–<100, ≥100 ms), writer stage maxima and bins, and bounded intervals. Each phase retains at most 96 stage, 96 writer and 96 app-clock intervals. The observer binds Present calls to the renderer that reads the MF player's registered shared textures. A second renderer consuming them, a changed stream, missing target renderer, missing phase, backward clock, seek, a warm visibility/geometry/control change, missing comment surfaces, buffering, unordered Present completions, an unfinished call at report time, or omitted warm evidence makes the comparison ineligible. Require renderer, view and overlay successes within one second of each sampled phase edge. Client dimensions in the receipt are DIPs. The configured High selection and decoded dimensions do not prove codec or segment properties.

A warm gap of at least 100 ms gets a stage signature only when one qualifying stage is wholly inside the same renderer's successful Present completion gap. A writer or MF tick signature also requires an overlapping native-view gap. Writer segments use only paired writer acquisitions/releases with S_OK and successful transfer. Competing or missing evidence is `unknown`. View and overlay gaps without overlapping Present evidence remain listed as `unknown`. When one app clock interval overlaps a gap, its receipt describes whether the existing confirmed position advanced or repeated. This is a playback-clock observation. Overlay callbacks indicate scene work. Present success indicates application submission.

Call the repeat discriminating only when both observations are eligible, their client dimensions and recorded motion setting match, and the same non-unknown warm stage signature occurs in both. With no warm gaps, gaps confined to startup, a single eligible run, or no repeated warm signature, the result is inconclusive. A repeated signature narrows the measured software boundary. Physical presentation, audible continuity and the root cause remain unverified.

There are no screenshots or media in the receipts. Keep local receipts and profiles on the test host. Share only the bounded counts, maxima, stage names and eligibility result.
