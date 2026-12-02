# Measure the inline MF writer on Windows

This branch starts from the synthetic handoff at `39bbe1e0b5941f19c3f1978c9f7c60410d63cdf9` and app base `992d9b6baeba9bc6eb2e04b7d8fe576c9a3365ab`. It adds an instrument-only fixture that runs the existing Media Foundation engine, native player view, first-presentation policy and DXGI renderer on their existing threads.

The proposed live worker has an unresolved ownership boundary. The current engine is created on the UI STA. COM agility or marshaling can make an interface callable on another apartment, but cannot establish that a transfer will release the engine or device locks needed by UI clock, seek, pause and shutdown calls. `TransferVideoFrame` exposes no cancellation or timeout. The UI cannot wait for a worker proxy that may need the STA to pump messages. Current close releases the engine, notify allocation and texture ring, while scene or readback code can still reference the last published surface. A safe native worker needs a validated contract for those calls and resource lifetimes through close and reopen. The current experiment leaves that change parked. [Media Foundation and COM](https://learn.microsoft.com/en-us/windows/win32/medfound/media-foundation-and-com) · [TransferVideoFrame](https://learn.microsoft.com/en-us/windows/win32/api/mfmediaengine/nf-mfmediaengine-imfmediaengine-transfervideoframe) · [DXGI keyed mutex](https://learn.microsoft.com/en-us/windows/win32/api/dxgi/nf-dxgi-idxgikeyedmutex-acquiresync)

## Run the generated-media fixture

Use a Windows x64 or ARM64 host with hardware D3D11, normal UI access and FFmpeg with H.264 and AAC encoders. The test generates its own 12-second A/V file in a temporary directory. It opens one native player window, with no account, external source, or capture. Leave the window visible. Use a separate process for each mode. The watchdog ends an incomplete control sequence as a failure.

```powershell
go test -mod=readonly -tags mygo_mf_stall_observer,mygo_mf_stall_fixture -c -o mf-stall-fixture.test.exe .
if ($LASTEXITCODE) { throw 'fixture build failed' }
Remove-Item Env:MYGO_MF_STALL_CASE -ErrorAction SilentlyContinue
foreach ($mode in @('baseline', 'observe', 'inject')) {
    $env:MYGO_MF_STALL_TRIAL = $mode
    $env:MYGO_MF_STALL_REPORT = Join-Path $env:TEMP ('mf-stall-' + [guid]::NewGuid() + '.json')
    .\mf-stall-fixture.test.exe -test.run '^TestMFStallOrdinaryPlayer$' -test.v -test.timeout=90s
    if ($LASTEXITCODE) { throw "fixture failed in $mode" }
}
$env:MYGO_MF_STALL_CASE = 'early-close'
foreach ($mode in @('baseline', 'observe')) {
    $env:MYGO_MF_STALL_TRIAL = $mode
    $env:MYGO_MF_STALL_REPORT = Join-Path $env:TEMP ('mf-stall-close-' + [guid]::NewGuid() + '.json')
    .\mf-stall-fixture.test.exe -test.run '^TestMFStallOrdinaryPlayer$' -test.v -test.timeout=90s
    if ($LASTEXITCODE) { throw "early close failed in $mode" }
}
```

Baseline runs without a recorder. Observe runs the same startup seek, ordinary seek, resize, paused seek, resume and close, with bounded recording. The script uses the confirmed position already read by the view. Inject runs that same sequence and, once the first picture is confirmed, sleeps once for 200 ms **after** successful native transfer and **before** the existing writer releases its key. The injection is called only from the test with generated media. The normal application has no switch for it. A successful injected test requires exactly one paired hold, no report overflow, an enclosing native view, and enclosing gaps between overlay scene callbacks and between `Present` S_OK returns.

## Read the report

The report keeps 96 anomalous writer records and 96 slow-stage records at most, plus totals and overflow counts. Each writer row binds an engine, a shared-surface ID and an observed seek-request generation to acquisition, transfer and release timestamps. Generation records issuance and does not establish the frame PTS. The timestamps are relative to the same Go monotonic clock. To partition a successful hold, subtract consecutive entries in the timestamp array:

| Interval | Interpretation |
|---|---|
| Acquire return → Transfer enter | Preparation after acquisition |
| Transfer enter → Transfer return | Elapsed time around the exact MF native call |
| Transfer return → Release enter | Work after transfer, including the intentional fixture hold |
| Release enter → Release return | Elapsed time around DXGI release |

Only exact S_OK acquisition and release with all timestamps in order form a pair. Go timestamps bracket the native call and include its trampoline, scheduler and driver waits. The close marker means the Go close method returned. Its counter supplies no native shutdown HRESULT. `max_record_completion_cost_ns` times recording after a timestamp was taken and supplies a partial instrumentation bound. The report contains no media payload, URLs, paths, credentials or pixel data. Keep it local.

These joins are valid only for the one-window fixture. An overlay callback is evidence of scene work, and a successful DXGI call is evidence of application submission. Physical display, audible continuity, multi-window correlation and any improvement in real playback remain separate questions.
