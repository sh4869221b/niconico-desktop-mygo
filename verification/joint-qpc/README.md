# Source-only joint-QPC verification

Experimental verification from app commit `992d9b6baeba9bc6eb2e04b7d8fe576c9a3365ab`, MyGo 0.11.1 and Go 1.27.4. The Windows renderer and Media Foundation paths in the dependency update match the previous base. The joint recorder and the compare launcher come from the previous verification branch. This branch changes the preflight receipt transport and adds tests.

The receipt writer stages `readiness.json.tmp` beside `readiness.json`. On Windows the reader opens with delete sharing, and the writer uses `FileRenameInfoEx` with POSIX replacement. A reader with an existing handle sees the previous complete snapshot, while a fresh open sees its replacement. The first failure stage and OS error code are recorded in the final capture on normal shutdown. `WriteError` remains sticky and disqualifies the trial, even if a later receipt writes successfully. An unsupported filesystem also fails the existing gate. The short stop deadlines, 100µs limit, geometry, clock, seek and coverage checks retain their previous values.

For a failed short run, check `Readiness.WriteErrorStage` and `Readiness.WriteErrorCode` in the local final capture, then the guard shutdown result. Missing final output leaves the cause unknown. Keep the capture on the test computer. After reviewing the branch CI, use the build and preflight instructions below with the exact branch commit. Independently accepted results from the earlier verification branch can be compared only under the same conditions. The previous READY failure with zero valid joint intervals supplies no comparison sample.

The synthetic writer-isolation model showed fewer UI gaps while a late video frame remained late. Reader and Present stalls still stopped scene updates. This branch exercises receipt transport in CI and leaves actual playback, display and audio verification to a separate run.

## Separate Windows source worktree and build only

Publishing this source is separate from permission to fetch it on another computer, build there, or run the resulting private diagnostic. Follow the applicable independent tool approvals. This is not a retry or alternate transport of a previously blocked binary. Do not publish build outputs or use ordinary app/profile directories.

After the exact diagnostic **commit** is approved for use, in an existing authorized clone:

```powershell
$commit = '<verified 40-hex diagnostic commit>'
$source = Join-Path $env:TEMP ('MyGo-joint-source-' + [guid]::NewGuid().ToString('N'))
$out = Join-Path $env:TEMP ('MyGo-joint-build-' + [guid]::NewGuid().ToString('N'))
git worktree add --detach $source $commit
if ($LASTEXITCODE) { throw 'worktree failed' }
& (Join-Path $source 'verification/joint-qpc/Build.ps1') -ExpectedCommit $commit -OutDir $out
```

Do not substitute the formal base commit: it does not contain the verification code. Do not use the old private tree ID as a commit. Build.ps1 requires a clean worktree, the supplied exact HEAD, formal-base ancestry, an already available Go 1.27.4 and unused output outside the worktree. It sets process-local build variables and restores them, uses task-local dependency/build caches and existing normal Go module verification, and neither installs an SDK nor changes persistent PATH. Standard module downloads may be needed. Stop on missing tools, approval, module or build errors; do not disable integrity checks or change authentication. The script builds only, copies the eight source runtime scripts and required notices, and generates checksums/source metadata locally. It does not run the app or tests.

Windows build and native execution are different validation steps. A cross-build, Linux helper or PowerShell syntax review does not prove Windows COM, normal Quit, pipe detection, native rendering or actual performance. No release/Scoop/CI artifact publication is part of this branch; do not manually dispatch a release workflow.

## Source tests on a Cloud/Linux build host

Use Go 1.27.4 and source-root `go.mod` without edits; keep build/cache outputs outside the worktree:

```text
go test -mod=readonly ./... github.com/egoist/mygo/naturalobs
go test -mod=readonly -race -count=10 ./internal/preflightstop github.com/egoist/mygo/naturalobs
python3 -m unittest discover -s verification/joint-qpc/tests -v
```

Python tests invoke the same `preflight.main run A1` entry in-process, substituting only a fixed self-generated Linux child. Their temporary `.exe`-named sentinel is plain text and never executed; the normal checksum verifier still runs. Every real helper sample is deliberately incomplete and must be rejected. A production 20-second deadline case is included. The source contains only synthetic identities/counters; all test output and temporary files stay local. Windows `go test -c` can compile relevant tests without running them. Running Windows tests requires separate execution permission.

## Only after separate execution permission

From the locally built output, first `python compare.py verify`. Use an isolated anonymous profile with `roaming`/`local`; do not copy normal APPDATA, accounts or user settings. Existing Python3 is required; do not install software or directly launch the EXE to work around a gate. Refuse external MYGO_* overrides.

```text
python preflight.py run A1 --folder ../preflight-once --existing-profile ../profile --acquire-mode boundary --clock-mode qpc --joint-series on
python preflight.py review --folder ../preflight-once --output ../preflight-review.json
```

One short attempt: public sm22327294, single initial High request, actual 640x480, outer 1046x694/client 1044x661, danmaku/list/follow ON, rate1, natural unseeked start. Arm near zero with Ctrl+Alt+F9 then ordinary Play. No seek-to-zero, mid-run quality change or repeated attempt after invalid data. Stop on black video, missing High, dimension/config mismatch or unexpected input.

Preflight has independent monotonic fixed deadlines: first Version4 receipt within15s, preparation/start notification within120s, then20s from first received positive arm/start identity. READY or receipt changes never extend the deadline. READY can close early. Normal Quit is requested only over the inherited owned-child stdin pipe; after3s grace, force only that still-live child, then bound exit confirmation to2s. Sender I/O cannot hold the stopping thread. An unresponsive OS process-creation syscall or OS scheduler is not a hard-real-time guarantee; the20s origin is notification reception, not physical video/audio start. Missing notifications remain bounded by preparation. Long `compare.py run` has no short timer or stdin stop mode.

Require confirmed shutdown, no force/timeout, READY and every original adoption gate before any long trial. Inspect Guard reason/relative stop timestamps separately from readiness.explain and QPC validation. At10MHz,100.0us is the existing boundary;100.1us and138.8us remain rejected. Do not reinterpret an invalid sample as valid. WindowCount0 is not a zero-hitch result. Keep raw logs, OS identities and runtime data on the test computer; do not commit or send them.

A conditional long run still requires its own matching accepted short receipt and unchanged138–240s core/padding134–244s. Preserve actual video Rect, source/generation, High, flags and seek0. Never seek to196s. Existing ABBA is overlay/follow ON/OFF; different software EXEs must use separate series and receipts. Compare only independently valid records at equal actual Rect/configuration; differing window content geometry makes the comparison ineligible.

## Interpretation and limits

UI host-event completion is not physical display or proof that video pixels changed. It includes an event that may return early for paced waiting. Writer completion is not new-picture presentation. The snapshot stream is an already published UI clock notification. These sources cannot identify OS Ready time, GPU/driver waiting, audio continuity or A/V synchronization. The native API timeout bounds a key-wait request, not total wrapper/syscall/scheduling/release/Present elapsed time. Do not shorten it or change mutex ownership as a purported fix.

The narrowly testable next experiment is a synthetic main-thread model with writer-acquire/transfer/release stalls versus reader/Present stalls injected separately, an independently advancing media timeline and UI heartbeat, followed by a generation-safe latest-frame design only if it shows improvement without stale frames or altered seek/pause/lifetime semantics. This branch does not implement a product fix or add that experiment.

## Native QPC comparison lane

For a new short preflight and its matching longer run, add `--acquire-mode boundary --clock-mode qpc-native --joint-series on` to the supplied commands. Use a fresh output directory per run and require independently accepted results from both sides before comparing. Keep the same EXE, video sm22327294, High 640×480, actual 1044×661 client and identical video rectangle, zero seeks, and 138–240s measurement interval. Keep flag/configuration differences deliberate and separate. Existing `qpc` still uses the strict 100µs cross-clock checks. An old raw file or receipt cannot be used in the new lane. Go-side phase budgets remain on the Go clock and must not be placed on the QPC timeline.

The new lane stamps the existing UI completion and public clock callbacks directly on the UI pump. Native calls retain their raw QPC boundaries and thread/lifetime checks. The recorder binds to one arm, epoch, source, host and media generation. Writer pairs also check surface identity, generation and key. The local field `Joint.OriginFromBridge` converts a retained relative joint tick into the same raw axis as native and verified DXGI data by adding `Acquisition.Bridge.Begin.QPC` and the offset. Verify the frequency and exact DXGI present-ID mapping before any interval comparison. A writer pair does not identify which decoded frame was shown.

Admission fails for missing native attempts, invalid stamps, context changes, unresolved notifications, overflows or incomplete retained windows. An absent retained window supplies no positive evidence about a disputed event. Never interpolate missing callbacks or treat an unknown assessment as evidence of smooth playback. This remains an in-app probe. It has no physical display, audio, GPU-fence or scheduler measurement.

The native lane removes two QPC reads per native attempt and adds one per observed UI completion or clock callback. It uses the same bounded storage and has no new per-event file I/O. The actual cost depends on frame cadence and attempt count. Measure the enabled/disabled difference independently before attributing a performance change to the product.
