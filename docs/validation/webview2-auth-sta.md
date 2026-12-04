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
