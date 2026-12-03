# Generated-media MF owner fixture

This fixture extends the experimental Frame Server at `b23675e0ac59bb7e33849f32255d506723e9153b`. It uses a generated local MP4 and the existing native player view, first-picture gate, seek and quality handlers. Only the Windows fixture built with `mygo_frameserver,mygo_mf_owned_fixture` calls the new opener and installs the comment clock hook.

## Ownership and the comment clock

The Frame Server's locked MTA thread creates and shuts down Media Foundation, samples it, handles controls, and performs transfer and readback. UI code submits control requests and sees completed frames. A resized or replacement window never borrows the MF texture or its staging resource. The worker requires successful keyed acquire and release, copies out the decoded pixels, and publishes an immutable buffer for the ordinary renderer to upload. This small-frame copy is a fixture boundary. It does not qualify 1080p performance or a zero-copy GPU handoff. A late frame is excluded after a seek or close. A replacement waits on the worker, away from the UI thread, for the preceding owner to finish and report successful shutdown. The callback has native reference counting, so the owner's release cannot free it while MF still holds a reference.

The exposed Media Engine interface supplies the media clock through `GetCurrentTime`. It does not expose the independent audio time source for this pipeline. The fixture uses a **comment-drawing estimate only**. It requires two progressing, recent same-revision samples around the 1× playing state, in the ready state, with an already presented picture. Monotonic elapsed time can extend the last sample for at most 250 ms, capped by the clip duration. A control request or observed MF wake invalidates it. Waiting, stalled, device/endpoint loss, seek, pause and similar transitions prevent reusing old evidence. An expired or unavailable estimate falls back to the ordinary drawing time. No estimate is written as a confirmed position, fed into seek or initial presentation, or used for playback, history, or audio. Event arrival can lag the underlying state. There is no bound here on actual audio error during an unsampled discontinuity. [Media Engine methods](https://learn.microsoft.com/en-us/windows/win32/api/mfmediaengine/nn-mfmediaengine-imfmediaengine) · [MF event codes](https://learn.microsoft.com/en-us/windows/win32/api/mfmediaengine/ne-mfmediaengine-mf_media_engine_event) · [Presentation clock](https://learn.microsoft.com/en-us/windows/win32/medfound/presentation-clock) · [MF and COM](https://learn.microsoft.com/en-us/windows/win32/medfound/media-foundation-and-com)

## One bounded Windows comparison

On an approved Windows x64 host with Go and FFmpeg (H.264 and AAC encoders), build the test and run each case in a separate process. The program generates its own 640×360 and 320×180 clips in a test directory. No profile, signed-in material, playback stream, or recording is needed.

```powershell
go test -mod=readonly -tags mygo_frameserver,mygo_mf_owned_fixture -c -o mf-owned-fixture.test.exe .
if ($LASTEXITCODE) { throw 'fixture build failed' }
foreach ($case in @('baseline','observe','hold','close')) {
    $env:MYGO_MF_OWNED_TRIAL = $case
    & .\mf-owned-fixture.test.exe -test.run '^TestFrameServerOwnedGeneratedWindow$' -test.v -test.timeout=95s
    if ($LASTEXITCODE) { throw "fixture failed: $case" }
}
```

- `baseline` uses the regular MF path and `observe` uses the owner with no hold. Both must display within the ordinary 20-second first-picture policy, then resize, pause, seek, switch to the lower resolution while paused, resume and close.
- `hold` injects one 200 ms delay after a successful MF transfer and before releasing the writer key, once the drawing estimate is established. It requires the same delivered frame, at least eight comment draws and an advancing estimate during the hold, and main-thread dispatch of a resize. The same control sequence follows.
- `close` closes the window while the held write is outstanding. This cancels the fixture's artificial wait and requires owner shutdown to complete after the native call and release. Native MF calls have no cancellation guarantee. The test watchdog reports a failure instead of freeing an active owner.
- Portable tests exercise the bounds and invalidation of the estimate, immutable frame delivery, stale generation rejection, headless resize and input, and close during a simulated outstanding call. The Windows fixture must still establish actual cold startup, device shutdown and renderer behavior. No inference about the audible clock or real-video improvement is drawn from the fixture.

Run the native cases once as a qualification step when useful. Stop at the first failure. The old Frame Server had cold-start failures even before this copy path was added. Running another existing long real-video measurement would not resolve this gate.
