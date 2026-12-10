# Windows x64 GStreamer D3D11 smoke

The experiment is based on public GStreamer probe commit
`14e8a86d7a5dd909356cf6a27036f92c5df06a46`. It requires the
`mygo_gstreamer_probe` build tag and a synthetic loopback master processed
by the existing MyGo player view. Ordinary Windows playback still uses
Media Foundation.

Use an already available, official x64 GStreamer 1.28.9 runtime and a
pinned FFmpeg with `libx264` and AAC encoders. The existing workflow and
`windows-wheels.txt` contain the SHA-256 locks for the external Cerbero
wheels and fixture encoder. The runtime directory must have `bin` and
`lib\gstreamer-1.0`. Keep the two tools external to the kit. No account,
installer, actual media, screen capture or audio device is needed.

To use the pinned public packages without installing them, open a
temporary PowerShell session and run the following from the checkout.
When running from the unpacked kit, call its copy of the same script
with the same directory argument.

```powershell
$staging = Join-Path $env:TEMP ("mygo-gstreamer-" + [guid]::NewGuid().ToString('N'))
& .\verification\gstreamer-backend\prepare-windows-runtime.ps1 -Directory $staging
```

The helper downloads six SHA-256-pinned x64 Cerbero wheels, extracts
their archives and stages only DLLs. It verifies the FFmpeg ZIP before
extraction. It sets only the two variables in the current PowerShell
process. Remove the temporary directory after closing the probe.

## Command

Use the locally cross-built Windows x64 test executable or build it from
this exact source with Go 1.27.4.

```powershell
go test -mod=readonly -tags mygo_gstreamer_probe -trimpath -buildvcs=false -c -o MyGo-GStreamer-D3D11.test.exe .
$env:NICONICO_MYGO_GST_ROOT = '<absolute existing GStreamer 1.28.9 root>'
$env:NICONICO_MYGO_GST_TEST_FFMPEG = '<absolute existing ffmpeg.exe>'
$env:NICONICO_MYGO_GST_TEST_720P60 = '1'
$env:NICONICO_MYGO_GST_TEST_RENDERER = 'hardware'
$probeArgs = @('-test.v', '-test.timeout=90s', '-test.run=^TestGStreamer')
foreach ($mode in 'mf-aac', 'native', 'gpu-shared') {
    $env:NICONICO_MYGO_GST_TEST_DECODERS = $mode
    & .\MyGo-GStreamer-D3D11.test.exe @probeArgs
    if ($LASTEXITCODE -ne 0) { throw "Rejected diagnostic lane $mode" }
}
Remove-Item Env:NICONICO_MYGO_GST_ROOT, Env:NICONICO_MYGO_GST_TEST_FFMPEG, Env:NICONICO_MYGO_GST_TEST_720P60, Env:NICONICO_MYGO_GST_TEST_RENDERER, Env:NICONICO_MYGO_GST_TEST_DECODERS
```

The public branch's Windows x64 workflow builds the test executable and
creates the kit in the disposable runner's temporary directory. The
run log records the checked-out source SHA, tree, EXE SHA-256 and ZIP
SHA-256. To regenerate a kit from the same public commit using a fresh
file name, run the following from the checkout after building the EXE.
Treat the runner hashes as the identities of its own build. Cross-host
rebuilds can produce different binary and archive hashes.

```powershell
python .\verification\gstreamer-backend\build-d3d11-kit.py MyGo-GStreamer-D3D11.test.exe MyGo-GStreamer-D3D11.zip
Get-FileHash -Algorithm SHA256 MyGo-GStreamer-D3D11.test.exe, MyGo-GStreamer-D3D11.zip
```

The workflow runs the synthetic negative tests and software H.264 with
software or Media Foundation AAC. Hosted Hyper-V does not run the strict
GPU lanes. For a GPU smoke, use the three comparison lanes above on the
same supported Windows adapter. Runner binaries are ephemeral.

The subprocess generates eight seconds of 1280×720 60 fps H.264 and a
separate 48 kHz AAC track. All lanes use the same controls, 960×560 view,
green danmaku, one-buffer appsink and input generation. It checks a red
frame and visible danmaku before pausing, the blue frame and danmaku after
seeking via the UI, decoded audio/video PTS, continued playback, EOS and
teardown. The audio sink is silent. For a CPU-only control use mode
`software` with the renderer variable unset.

| Mode | Video decoder | Texture handed to MyGo | Playback video copies |
| --- | --- | --- | --- |
| `mf-aac` with hardware renderer | Software H.264 | CPU NV12 | CPU plane copy and GPU upload |
| `native` | D3D11 H.264 | CPU NV12 | CPU plane copy and GPU upload |
| `gpu-shared` | D3D11 H.264 | D3D11 shared BGRA | GPU conversion and explicit GPU-to-GPU BGRA copy |

Only the video decoder is required to use the GPU in the last two lanes.
The same `mfaacdec` audio decoder is selected in all three comparison lanes.
Functional readbacks around startup and seek validate the synthetic scene's
pixel content in memory. That readback, UI event pumping and fixture overhead
are outside the playback video-copy counters. This is a path acceptance
smoke, with no measurement of physical presentation, audio output, power or
decoder throughput. The shared path has a GPU copy per accepted frame.

## Evidence and failures

* Check registry entry, plugin load, and factory availability separately.
  The probe lists both `d3d11h264dec` and registered
  `d3d11h264device{index}dec` factories. It reads their `adapter-luid`
  properties and ranks only a factory on the MyGo hardware renderer's
  adapter for each GPU lane. Unknown LUIDs and a missing match fail
  before playback. The actual factory and LUID are checked again on
  the running graph. A missing primary factory alone proves nothing
  about alternate adapters.
* The test checks the active decode graph after startup and the seek, the
  decoder's current source caps, decoder/producer/renderer adapter LUID,
  renderer identity, app surface type, and CPU/GPU frame-copy counts.
  Shared mode rejects decoder fallback, a CPU video surface, a different
  adapter, upload/download elements, and zero delivered GPU copies.
* Shared mode insists on D3D11 NV12 at conversion input and verified
  allocator-backed D3D11 BGRA at the appsink. It copies from the source
  subresource on the same GStreamer immediate context to a three-slot
  app-owned shared ring. The producer pins its OS thread during device
  locking and releases the keyed mutex before publication. A busy writer
  records rejection and holds the previous valid picture. A native error
  stops the lane. The compiled experiment requires one fixed rendition.
* The smoke exercises an initial play, one accurate nonzero paused seek
  and resume. Epoch checking discards an in-flight result captured before
  the seek. The new sample's segment start and actual PTS guard against
  a stale sample. Repeated same-target seeks and arbitrary live HLS
  discontinuities require separate native coverage.
* The prior Windows Server 2025 Hyper-V run loaded the D3D11 plugin
  and lacked the primary H.264 factory. The current software comparison
  reports the complete registered H.264 factory list. Hardware acceptance
  requires matching adapter evidence and a completed shared lane on a
  supported Windows GPU. Cross-builds establish compilation.

## 720p60 race observation control

With the older up-to-20-frame settling loop under Go race detection on
Linux, the first decoded video sample was at PTS 0. A single UI
observation took up to 4.723 s. The first qualifying video/audio PTS
pair was 4.733/4.736 s, after the four-second red interval. The trial
failed the red-image gate. A/V samples reached the end of the clip.

The probe now draws one ordinary MyGo view frame per observation. With
the same input and unchanged picture/A/V acceptance, two race runs saw
their first qualifying video frames at 0.433 s and 0.550 s and both
passed red/blue, danmaku, seek, resume and EOS. This change affects the
test observer only. Set `NICONICO_MYGO_GST_TEST_LEGACY_SETTLE=1` in a
local race run to exercise the original observation cadence. The log
reports first decoded PTS and first qualifying observation separately.

[D3D11 decoder caps and adapter identity](https://gstreamer.freedesktop.org/documentation/d3d11/d3d11h264dec.html) ·
[D3D11 multi-adapter naming](https://gstreamer.freedesktop.org/documentation/d3d11/index.html) ·
[D3D11 conversion caps](https://gstreamer.freedesktop.org/documentation/d3d11/d3d11convert.html) ·
[Shared texture flags](https://learn.microsoft.com/en-us/windows/win32/api/d3d11/ne-d3d11-d3d11_resource_misc_flag)
