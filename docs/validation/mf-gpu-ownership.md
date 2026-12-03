# D3D11 GPU copy ownership check

The 1080p30 trial at `3d079c2ee0a6d87b4ea9e0754657da84f5be99c4` delivered 601 MF transfers and 1,170 successful Presents using normal MF, compared with 600 transfers and 803 Presents on the CPU bridge. Present p99 was 26.3 vs 36.9 ms, max 33.3 vs 60.9 ms, process CPU 0.280 vs 0.553 logical cores, and sampled working set 289.2 vs 302.5 MiB. GPU sampling lacked coverage. The CPU bridge is outside the production proposal.

## Ownership contract

The standalone native test uses three hardware devices on the same default adapter. A dedicated OS thread owns the generated producer and the bridge. The reader owns its D3D11 context and private textures. No thread accesses another thread's immediate context. An adapter or sharing mismatch fails setup; the test has no software or readback fallback. The test exercises this contract, with generated GPU colors standing in for MF frames. It does not wire the contract into MF or the MyGo window.

| Stage | Evidence required before ownership changes |
| --- | --- |
| Generated writer | Acquire source key 0 with exact `S_OK`, clear on the GPU, and observe the writer's GPU event before releasing key 1. Real MF will still use its existing keyed writer and requires the separate bridge-device acquire after a successful transfer and writer release. The MF API provides no query usable on the renderer's context, and an MF success receipt alone is insufficient. |
| Bridge | Acquire source key 1, copy to one of two distinct non-keyed shared slots, submit with `End(EVENT)` and `Flush`, and observe `GetData == S_OK` with a true result. Release key 0 successfully before publishing the slot ticket. All keyed acquire and release calls stay on the owner thread. |
| Reader | Claim the newest completed ticket and copy it into the inactive private texture. While the copy is pending, keep the previous completed private texture. Only the reader's own event completion admits the private destination and makes the shared slot writable again. The renderer never samples the intermediate texture in a shader. |

The intermediate slots use legacy `D3D11_RESOURCE_MISC_SHARED` and `GetSharedHandle` → `OpenSharedResource` on the same adapter, with compatible one-mip, single-sampled BGRA textures. The producer retains COM ownership until consumer teardown; these are borrowed handles with no `CloseHandle`. Only the source's NT handle uses `CloseHandle` after the bridge opens it. There are two intermediate slots, one reader copy at a time and two private destinations. A full queue drops a new candidate. The newest completed ticket wins and a late older completion cannot roll back the selected frame. The queue lock is held for metadata only. The prototype uses about five 1080p BGRA textures (39.6 MiB nominal, excluding driver allocation). [Sharing constraints](https://learn.microsoft.com/en-us/windows/win32/api/d3d11/nf-d3d11-id3d11device-opensharedresource) · [Legacy handle lifetime](https://learn.microsoft.com/en-us/windows/win32/api/dxgi/nf-dxgi-idxgiresource-getsharedhandle)

Seek and close invalidate the generation and the selected private picture immediately. Stale writes and reads can release their slots only after their corresponding GPU completion is observed. On a device error or unknown completion, quarantine the pool. The test fails and stops using those devices; the creator thread releases its own references after the reader exits. No native call is interrupted by freeing its context from another thread. A hung driver can still hold its owner thread. Restarting after removal in the app requires a new pool and fresh device/adapter qualification.

The offscreen canary explicitly flushes and polls its contexts. Its query worker's wait is bounded to two seconds per completion, and a test process timeout covers native calls. The intended visible renderer should submit through its normal render/Present path, poll once with `DONOTFLUSH` and retain the prior private image on pending completion. An ordinary draw of that image must continue to submit even when a video copy is pending, allowing the command buffer to make progress. A `Flush` on the UI, sleeping/polling on the UI, or using `AcquireSync(0, 0)` plus UI `ReleaseSync` would not establish that design. Driver CPU cost of copy, query and Present still needs measurement. [GPU event semantics](https://learn.microsoft.com/en-us/windows/win32/api/d3d11/ne-d3d11-d3d11_query) · [GetData results](https://learn.microsoft.com/en-us/windows/win32/api/d3d11/nf-d3d11-id3d11devicecontext-getdata) · [Asynchronous Flush](https://learn.microsoft.com/en-us/windows/win32/api/d3d11/nf-d3d11-id3d11devicecontext-flush)

## First Windows check

One canary run on an approved hardware D3D11 Windows x64 desktop. Build first; successful execution should take seconds, with three synthetic 200 ms hold scenarios and a 20-second process limit. No app account or media file is needed.

```powershell
go test -mod=readonly -tags mygo_mf_gpu_ownership -c -o mf-gpu-ownership.test.exe github.com/egoist/mygo/internal/gpu/d3d11
if ($LASTEXITCODE) { throw 'GPU diagnostic build failed' }
$env:MYGO_MF_GPU_OWNERSHIP = '1'
& .\mf-gpu-ownership.test.exe -test.run '^TestMFGPUOwnershipCanary$' -test.v -test.timeout=20s
$canaryExit = $LASTEXITCODE
Remove-Item Env:MYGO_MF_GPU_OWNERSHIP
if ($canaryExit) { throw 'GPU ownership was not established on this adapter' }
```

The check validates that the selected private-texture ticket stays unchanged while the writer key is held, that old producer and renderer completions are rejected after generation invalidation, and that a held writer drains on close. Four-byte red/green corner markers confirm the selected private textures before and after the hold. These isolated reads are outside the handoff. The canary neither samples the marker during the hold nor draws a visible UI. Portable tests exercise bounded scheduling, reuse only after completion, stale and duplicate tickets, and failure quarantine. A failed setup or a missing completion ends this trial. It calls for adapter/resource or synchronization diagnosis, rather than another long playback run.

## Gate for a later MF window pair

After the native contract passes, connect the bridge to the normal MF owner fixture. Keep the 20-second first-picture policy. `RenderStart` must only accept a view from the current generation after its private copy completes, followed by successful non-occluded Present. Pending or failed copies cannot open the first-picture/audio gate. The integration must also invalidate scene damage when a new private copy completes, even if the scene's image ID has not changed. Use current-generation tests for seek, window resize and held close before a timing comparison. Keep the private texture used for draw alive and ordered on the renderer's context before using it as a new copy target.

Use matching generated 1080p30 clips, window geometry, comments, and a fixed display for **one normal MF / GPU-owner pair**. Reuse the 3 seconds of media warm-up and 20 wall-clock seconds per arm from [the CPU-bridge protocol](mf-owned-1080p.md). Summarize MF transfer PTS/cadence, source bridge completion, private copy completion, dropped candidates, copy submission cost, UI/overlay/Present cadence, CPU and working set. A candidate that draws more often because it adopts fewer new frames does not satisfy the comparison. No physical scan-out or audible clock inference follows from these timestamps. No GPU-owner timing arm exists until the actual MF/window integration clears the preceding gates.

For GPU use, qualify the collector in both arms during that same warm window. Sample the test PID's GPU Engine instances at approximately 1 Hz on the same adapter, retaining physical engine identity long enough to match the arms. Compare an engine type only where both arms produce at least ten valid samples over at least fifteen seconds covering the common measurement window. Retain separate 3D, Copy and Video Decode reports. A missing engine row, a different physical engine population, or a provider timeout leaves the corresponding GPU metric unknown. Never turn a missing counter into zero or infer hardware decode from a counter name. The existing sampler groups by engine type; confirm common adapter/engine identity before using its values for a comparative claim. Keep CPU, working set and application cadence as separate results when GPU sampling is ineligible.
