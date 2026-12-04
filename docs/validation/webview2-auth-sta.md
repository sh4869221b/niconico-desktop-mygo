# WebView2 authentication STA feasibility

Baseline is MyGo v0.4.6 (dacd474f4f8453e68068cf3afd0a349e256ea109).

WebView2 requires a message-pumping STA for each control. Creation, callbacks, controller close and COM release belong to that owner. Microsoft documents that independently created environments with identical configuration and the same user-data directory can share a browser process group. The directory, profile name and private-mode settings must agree. A second environment must reproduce the effective runtime, language and arguments, including loader overrides and any fallback selected by the first environment.

- [WebView2 threading model](https://learn.microsoft.com/en-us/microsoft-edge/webview2/concepts/threading-model)
- [WebView2 process model](https://learn.microsoft.com/en-us/microsoft-edge/webview2/concepts/process-model)
- [Effective user-data directory](https://learn.microsoft.com/en-us/microsoft-edge/webview2/reference/win32/icorewebview2environment7?view=webview2-1.0.3967.48)

MyGo's current backend keeps the environment, window registry, per-profile cookie requests, initial-navigation barriers and hidden cookie view on the application STA. Cookie requests can use a ready official view or the hidden view. A new goroutine using that API still dispatches into the same STA. A second full Backend would replace process-wide window dispatch state. The probe instead gives each STA its own Win32 host, environment, controller and cookie manager. Its temporary user-data directory is verified before controller creation. Only a synthetic marker under a reserved domain is queried, with no navigation or account activity.

## Windows x64 probe

From the repository root on Windows with the supported WebView2 Runtime:

```powershell
go test -mod=readonly -tags mygo_auth_sta_canary -timeout 90s -count 1 -v -run '^TestAuthSTASyntheticSharedProfile$' github.com/egoist/mygo/internal/windows
```

Alternatively cross-compile the test executable with Windows/amd64 and run it on Windows with `-test.timeout=90s -test.v -test.run '^TestAuthSTASyntheticSharedProfile$'`. Require PASS, including an absent → present → absent result on the second STA and cancellation after issue with no result delivered. Controllers close on their owners after the callback has returned. A skip does not qualify as a pass. Record pass/fail and numeric timing if needed. This trial measures interoperability and cancellation, with no playback-performance measurement.

## Integration decision

A pass would justify a subsequent app-path experiment that hands the second STA immutable configuration and request metadata, with its own bounded queue and per-request generation. Keep official WebView navigation and profile mutations on their existing owner. Post results asynchronously, drop stale completions, and close the private controller on its STA before allowing profile teardown. Ordering between profile mutations, subsequent navigation and reads must be explicitly tested because the current backend tracks that ordering on one owner. Any compatibility or initialization failure needs the existing path to remain available. Check manual refresh, signed-in playback from an existing session, and sign-out visibility without duplicating the profile or retaining credential values for diagnostics.

Separating rendering would keep the current authentication ordering, but requires explicit UI/MF/D3D resource ownership and a frame handoff. The earlier GPU frame handoff experiment fell short of its real-playback improvement target. The second STA probe is a smaller way to test the authentication isolation premise before changing either production path. Shared browser processes may still contend for resources after a successful split.

## Application diagnostic build

The `mygo_auth_sta_diagnostic` build supports two arms in the same executable.
`MYGO_AUTH_STA=0` selects v0.4.6 periodic deferral. `MYGO_AUTH_STA=1` allows
periodic account checks during native playback and uses a separate STA for
the existing account request's cookie lookup. The official page, manual
refresh, startup check, and playback authorization still use their original
paths. A periodic probe is skipped while the official page is active or
opening. The ordinary build ignores the option.

Each probe creates and retires one hidden controller with the main
environment's directory and the named session's profile. It uses the accepted directory, language and browser
arguments from the original environment creation, including a successful
fallback with default options. Before creating a controller it verifies the
effective directory. Environment overrides already rejected by the probe
continue to produce a safe fallback. The HTTP status request remains in the
normal in-process worker, with the same endpoint rules. The UI receives
the login-state result. The probe preserves the previous status and goes
back to the deferral arm on an environment or cookie transport failure.
An explicit check can supersede a probe without waiting for COM
completion. The outstanding probe's owner continues to pump and retires
its controller after completion or timeout. A single probe is admitted
while an earlier probe drains. Check close during an outstanding request
separately on Windows. The application does not synchronously join the
probe during exit, so controller retirement before process exit is unverified.

First run the synthetic test three times in one test process with
`-count 3`. Record pass count, elapsed time, any class-unregister HRESULT,
and whether the test process and temporary profile retire. Class
unregistration 1411 remains a runtime observation to reproduce or rule out.

Build the app using:

```powershell
go build -mod=readonly -tags mygo_auth_sta_diagnostic -o MyGoAuthSTA.exe .
```

Run both arms serially with the existing authorized app profile, matching
video, selected quality, decoded dimensions, display and window geometry,
danmaku and comment panel. Use one short startup and shutdown check per
arm before comparing several warm periodic ticks. Exercise manual refresh,
a currently authorized playback, and official page session synchronization
under the approved account procedure. Treat a fallback as ineligible for
performance comparison. The diagnostic writes a fixed number of numeric records per attempted periodic check to stderr. Use separate
Windows app Present timing and process sampling to compare startup, CPU,
memory and frame gaps. The auth timestamps alone cannot establish a
rendering gap, physical display behavior, or audio behavior.

The app emits `auth_qpc_frequency`, `auth_check source start end`,
`auth_sta start end success`, `auth_mf_size qpc width height` and
`auth_present window frame previous current`. Source 0 is an ordinary
check (including startup and catch-up), 1 is a normal periodic tick,
2 is a dedicated-STA periodic tick, and 3 is a manual recheck. The MF
size comes from the existing native size query on a transferred frame.
A zero size means the query did not return S_OK. Match decoded size
before comparing. Present events include the first S_OK, every 120th S_OK
and gaps of at least 100 ms on each renderer. Their bounded asynchronous
queue can discard records under load. These events support long-gap
comparisons, with no complete interval distribution or display proof.
Measure startup using a common launch reference and the first successful
MF size receipt. The first Present of the player window can precede video. Sample process CPU and working set separately,
including the WebView2 process group consistently on both arms.

### Repeated retirement check

Run the synthetic profile test three times in the same Windows test process:

```powershell
go test -mod=readonly -tags mygo_auth_sta_canary -timeout 180s -count 3 -v -run '^TestAuthSTASyntheticSharedProfile$' github.com/egoist/mygo/internal/windows
```

Each iteration closes one owner while the other still reads from the
profile. Cleanup joins both owners, waits up to 12 seconds in total for
browser process handles obtained from the probe controllers, then removes
only the disposable directory created for that iteration. The process
handles are opened for synchronization only. A short, bounded retry covers
directory handles from retiring helpers. If ownership or process
retirement cannot be verified, the test fails and keeps the temporary
directory. Check for three PASS results, no retirement timeout or
directory-deletion failure, and note any WebView2 class-unregistration
warning such as 1411. Use the regular Windows app-approval process before
moving to signed-in A/B.

### Diagnosing the first dedicated check

The original probe rejected a nonempty language list. MyGo sets that list
during ordinary startup, before creating the original WebView2 environment.
This explained a source-level rejection in the application path even
though the synthetic probe, which previously supplied no language, worked.
The earlier application receipt carried no failure stage. Use the new
receipt to confirm how far the next trial gets.

`auth_sta_detail check start end stage reason has_hresult hresult` records
the operation. The HRESULT is an unsigned decimal value. When
`has_hresult` is 0, the last field is a placeholder. A native call can
return 0 and still provide no object, so `has_hresult=1` with HRESULT 0
does not mark success. `auth_sta_apply check qpc disposition` records the
UI dispatch result, with 0 for dropped or superseded, 1 for accepted, and
2 for preserving the previous display state and reverting to deferral.
The original `auth_sta` success flag covers the dedicated cookie transport.
An account verification failure following a successful transport is
reported separately by stage 50 and does not trigger the STA fallback.

| Stage | Meaning |
|---|---|
| 10–14 | Bridge/dispatch, session store, main environment availability, configuration override, or missing accepted configuration, respectively |
| 20–21 | STA COM initialization or native host window |
| 22–24 | Environment request, completion, or message-pump deadline |
| 25–27 | Profile-capable interface, effective-directory query, or directory mismatch |
| 28–30 | Controller request, completion, or message-pump deadline |
| 31–33 | Core view, Cookie Manager, or synthetic browser observation |
| 40–44 | Cookie request, completion, wait, properties, or transaction cancellation |
| 50 | Account verification after the transport, or a context failure at that boundary |

| Reason | Meaning |
|---|---|
| 0 | Completed |
| 1 | Failure without an HRESULT |
| 2 | Native result recorded |
| 3 | Local message-pump deadline |
| 4 | Canceled |
| 5 | Account-check context deadline |
| 6 | Prerequisite rejected |
| 7 | Account verification unavailable |

The operator needs the numeric records only. The original UI and the probe
each own their COM objects. The probe completes callbacks on its own STA and
releases references there. Its environment, controller and Cookie waits
have separate eight-second pump limits. The account context is 15 seconds.
An already-issued native request can still drain after cancellation, so
those limits are not a single end-to-end timeout. This revision does not
change them. A native wait expiry is distinguished from an immediate
HRESULT or a configuration rejection.

For the shortest application check, open one authorized diagnostic app
with the existing profile and `MYGO_AUTH_STA=1`. No playback or account
changes are needed. Leave the normal app view open through its first
60-second periodic tick. Retain one matching `auth_sta_detail` and
`auth_sta_apply` pair, then close gracefully. If disposition is 2 or the
pair is incomplete, stop the experiment there. Qualify the dedicated
path before doing another timed playback A/B. The configuration-selection
unit test and the disposable-profile canary now also cover a nonempty
language and can be run with
`-run '^TestAuthSTA(ApplicationAcceptsConfiguredLanguage|EnvironmentUsesAcceptedOptions|SyntheticSharedProfile)$'`.

### Localizing playback gaps around one dedicated check

The dedicated path creates a new STA, environment and hidden controller for
each check. After the cookie job it retires the controller, window and STA
before the account HTTP request starts. The existing browser process group
can stay alive because the original environment still owns its views.
The earlier `auth_sta` interval combines those steps, and `auth_sta_apply`
is a receipt after the UI callback. They cannot time the individual stages.

`auth_sta_span check phase start end` uses the same QPC counter as
`auth_present`. The diagnostic records at most one interval per phase
per check and emits them from the check worker after UI dispatch. A phase
that never ran or lacks a valid pair is omitted. The existing result and
fallback receipts retain their meaning.

| Phase | Interval |
|---|---|
| 1 | Snapshot request to the application STA and return to the check worker |
| 2 | STA launch through environment, host, controller and Cookie Manager setup to entry of the cookie job. Early setup failure also covers its partial cleanup |
| 3 | Cookie job entry through request, callback and selected cookie-property reads or timeout |
| 4 | Cookie job completion through controller, host and STA teardown. This times the probe's resources |
| 5 | Account HTTP client call through response body consumption and close. Cookie selection occurs before this interval |
| 6 | Result dispatch request through entry of the application UI callback |
| 7 | Application UI callback through commit or discard, including any invalidation and follow-on work that runs inside it |

Run one approved mode-1 session with the same authorized 1080p playback,
verified decoded size, geometry and danmaku settings. Start playback
early enough for a warm periodic tick. Use at least ten seconds before
one warm check and continue for a second after its apply receipt.
Stop after that window. Require a successful check and a complete set of
spans for that check. Compare the player renderer's Present intervals
of at least 100 ms with the spans, using positive interval intersection.
Report overlaps with their durations. Leave mixed, unobserved and
outside-phase intervals unattributed. This check localizes overlap.
It does not repeat the performance A/B or prove a cause.

Repeat a single window only if a result could distinguish phases that
overlapped or were missed. Consider a pre-initialized, idle auth-only
controller comparison if the observed gaps repeatedly concentrate in
setup or teardown. A retained controller would require owner-STA startup
and close, no idle polling, one outstanding job, and explicit handling
of session lifetime and fallback before performance testing. If the
gaps are in cookie processing, HTTP or UI dispatch, reducing controller
churn alone does not address those intervals.
