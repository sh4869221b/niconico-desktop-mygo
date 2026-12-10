# GStreamer HLS backend probe

Base `54338f0fe4e79fb4081b2a9fd0fc11b9c9edfc35`. This independent source experiment uses the
`mygo_gstreamer_probe` build tag and an explicit probe entry limited to an anonymous
loopback master playlist. The ordinary Windows `video.OpenURL` and Media
Foundation path are unchanged. There is no runtime installer or bundled DLL.

## Tested path and Windows acceptance

The test generates an eight-second VOD with separate fragmented MP4 H.264 video
and AAC audio renditions. The picture changes from red to blue at four seconds.
The test runs the normal MyGo native-player view and danmaku with a headless
renderer, clicks its pause control, uses the same seek handler, checks the
decoded picture and segment-relative A/V PTS, resumes and checks EOS and
pipeline teardown. The synchronized audio sink consumes decoded buffers silently.
It supplies decoded timestamps. An audible output path requires its own check.

The experimental route uses `playbin3`, `hlsdemux2` and a one-buffer leaky
`appsink`. It reuses the existing three-slot NV12 copy/paint path. Only the app
video queue and owned frame slots have those limits. HLS and decoder internals
use their own buffering. This is a CPU-plane upload path even if D3D11 decodes
the video on Windows. The Windows test checks both factory availability and
actual selection of `d3d11h264dec` and `mfaacdec`, and rejects fallback. Linux
factory availability is independent of what a Windows runtime exposes.

- [Adaptive demuxers and streams-aware playbin3](https://gstreamer.freedesktop.org/releases/1.22/#new-hls-dash-and-mss-adaptive-streaming-clients)
- [HLS demux](https://gstreamer.freedesktop.org/documentation/adaptivedemux2/hlsdemux2.html)
- [D3D11 H.264 output caps](https://gstreamer.freedesktop.org/documentation/d3d11/d3d11h264dec.html)
- [Media Foundation AAC decoder](https://gstreamer.freedesktop.org/documentation/mediafoundation/mfaacdec.html)
- [appsink queue behavior](https://gstreamer.freedesktop.org/documentation/app/appsink.html)

## Local and Windows smoke

Use Go 1.27.4 and the absolute path to an existing FFmpeg with the `libx264`
and AAC encoders. Run this from the repository root.

```sh
NICONICO_MYGO_GST_TEST_FFMPEG=/usr/bin/ffmpeg go test -mod=readonly -tags mygo_gstreamer_probe -count=1 -timeout 65s -run '^TestGStreamer' -v .
```

The test runs the generated loopback fixture in a fresh child with a minimal
environment and a disposable plugin registry. This prevents the ambient HTTP
proxy from intercepting the master playlist and keeps credentials and account
settings out of the pipeline and its encoder subprocess.

On an authorized Windows x64 test machine, point `NICONICO_MYGO_GST_ROOT` at a
previously available official GStreamer runtime root. The tagged test expects
a consistent x64 runtime with its DLLs under `bin` and plugins under
`lib/gstreamer-1.0`. The runtime must contain the factories reported by
`gst-inspect-1.0 hlsdemux2`, `gst-inspect-1.0 d3d11h264dec` and
`gst-inspect-1.0 mfaacdec`. The Go test verifies actual pipeline selection as
well. Missing DLLs/factories or a fallback are stop results.

```powershell
$env:NICONICO_MYGO_GST_ROOT = '<existing x64 GStreamer runtime root>'
$env:NICONICO_MYGO_GST_TEST_FFMPEG = '<absolute existing ffmpeg.exe>'
go test -mod=readonly -tags mygo_gstreamer_probe -count=1 -timeout 65s -run '^TestGStreamer' -v .
```

[Upstream Windows runtime documentation](https://gstreamer.freedesktop.org/documentation/installing/on-windows.html)

The branch's Windows Actions job stages GStreamer 1.28.9 PyPI wheels and the
fixture encoder under the runner's temporary directory after SHA-256
verification. It runs the same fixture with software H.264 and AAC, with
software H.264 and mandatory Media Foundation AAC, and with mandatory D3D11
H.264 and Media Foundation AAC. Each lane checks actual decoder selection.
The Media Foundation AAC lane is independent of the runner's D3D11 video
capabilities. A missing D3D11 H.264 decoder still fails the D3D11 lane.

## GPU handoff still to verify

An appsink can be constrained to `video/x-raw(memory:D3D11Memory),format=NV12`
in a separate probe. Require the negotiated feature and
`gst_is_d3d11_memory` before inspecting the `ID3D11Resource`, device and
subresource through the typed APIs. Confirm adapter LUID, format, device
ownership and the sample/pool lifetime without CPU mapping. MyGo's
`scene.Surface.Native` currently expects a shared BGRA NT handle and a keyed
mutex. The renderer uses `OpenSharedResource1` and its own handle cache keyed
by `NativeID`. A retained GstMemory or raw texture pointer does not satisfy
that contract. A minimum compatible bridge on the same adapter needs GPU
NV12-to-BGRA conversion and an owned keyed-mutex texture ring. Convert directly
into that ring or copy the converted BGRA surface into it on the producer's
device, then use the existing renderer and danmaku. Handle and
sample retirement must cover seek generations and GPU completion. This
experiment makes no zero-copy, physical display or audio continuity claim.
[Typed D3D11 memory APIs](https://github.com/GStreamer/gstreamer/blob/1.26.2/subprojects/gst-plugins-bad/gst-libs/gst/d3d11/gstd3d11memory.h) · [D3D11 format conversion](https://gstreamer.freedesktop.org/documentation/d3d11/d3d11convert.html)

## Runtime licensing

The Go code loads an external GStreamer runtime dynamically. GStreamer core and
official plugin modules follow the upstream LGPL policy, with BSD/MIT exceptions
for some code. A specific distribution can contain dependencies with different
terms, and local Linux codecs do not establish Windows package contents or
license closure. No external runtime, codec binary, generated fixture or
account material is included here.
[Upstream licensing policy](https://gstreamer.freedesktop.org/documentation/frequently-asked-questions/licensing.html)

## Cloud validation

Cloud Linux had GStreamer 1.26.2 with `openh264dec` and `faad`. The first
attempt with the ambient HTTP proxy stopped at the native HTTP source with
`Internal data stream error`. The isolated test child ran the fixture through
the ordinary pause and seek controls, fetched 11 video and 13 audio fragments,
reported appsink max-buffers 1 and matched decoded A/V PTS at the paused
seek in the observed sample. The normal Linux suite and two focused race
runs passed. Windows x64 tagged test cross-compilation and vet passed, and
the untagged Windows GUI build was byte-identical to the fixed base build
with `-trimpath -buildvcs=false`. Windows runtime DLL/plugin loading,
native hardware decoding, device negotiation and audio output are untested.
