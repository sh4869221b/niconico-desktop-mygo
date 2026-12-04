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
environment's directory and the named session's profile. It accepts the
standard environment configuration and rechecks the effective directory
before creating a controller. The HTTP status request remains in the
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
performance comparison. The diagnostic writes a bounded numeric QPC start,
end and success flag per attempted periodic check to stderr. Use separate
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
