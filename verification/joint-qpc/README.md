# Source-only joint-QPC verification

Experimental diagnostics on exact formal v0.4.3 `bf8ddf1a97bfa118b83d053b8811640e047d33f1`; not a playback fix or release. This branch adds diagnostic Go source, launcher/analyzer Python source, synthetic tests and this build procedure. It contains no new executable, archive, captured output, profile, credential, movie, screenshot or PCM. Product assets already present in the formal base (including icon PNG/ICO, Windows resource `.syso` and generated shader Go source) remain unchanged; a complete Git tree is therefore not exclusively text. No new asset or binary is added by this diff.

The Go diagnostic source was restored to the previously verified private tree `7305e54befd9249fbe6f45c0f5583c112162cfbd` before adding this source harness. The joint recorder, strict clock/coverage/geometry criteria, three-surface ring, acquisition timeouts, retry and render behavior are unchanged. The one v0.4.3 integration adaptation counts seeks at `seekAt`, including new internal retries, without counting twice in `seek`. Keep MyGo 0.11.0, Go 1.27.4 and the formal local fixes. The old observation schema name remains intentionally unchanged; identify software versions by the immutable build/source commit.

The Python stopping helper was reconstructed from its documented protocol; byte identity to an unavailable older helper is not claimed. Tests pin unchanged analysis scripts and preflight acceptance AST. A historical whitespace-only warning in `naturalobs/readiness.go` is retained to preserve the Go source identity.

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
