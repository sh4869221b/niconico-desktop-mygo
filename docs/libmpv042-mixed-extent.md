# Mixed audio and video extent in libmpv 0.42.0

This bounded test exercises the MyGo loopback HLS handler and the demux/player interface independently of the application renderer. It generates clear H.264 and AAC locally and accepts no media, account or upstream URL. The Windows test checks the official x64 LGPL DLL against the release archive and DLL SHA-256 pins. Its null audio/video outputs and software decoding isolate the parser and player clocks. The separate hardware-rendering and WASAPI controls retain their own acceptance criteria.

## Generated controls

Both playlists always declare six two-second segments, media sequence 1 and ENDLIST. Every encoded fragment is distinct and present. The test holds one track byte-for-byte constant while changing the extent of the other. There are no discontinuity tags or backward packet steps.

| Case | Actual audio | Actual video | What it tests |
| --- | ---: | ---: | --- |
| Balanced | ~12 s | 12 s | Nominal cursor and full transfer |
| Short audio | ~2 s | 12 s | Whether the player can continue on video after audio runs out |
| Mixed | ~2 s | 6 s | Whether both queue endpoints and the player can stop early under the same 12 s declaration |
| Balanced after a canceled 206 | ~12 s | 12 s | Whether one interrupted attempt can coexist with full ordinal coverage and normal playback |

For the last case the test registers the generated video playlist in the normal relay, starts an open-range GET for the first video fragment and cancels after the downstream writer accepts 32 bytes. A separate reader then opens the complete asset from the start. The observer must record exactly one canceled, incomplete response, six distinct completed resources per playlist, and a false strict transfer verdict. This controls a preceding abandoned attempt. A persistent error or a partial response consumed by a decoder would be a different experiment.

FFprobe compares packet count, order, payload hash, timestamps and durations directly and through the actual relay, in memory. It independently verifies increasing packet times and the expected track extents. Each Windows case starts a fresh relay and counter set for libmpv. The mixed case also opens the direct origin with the same DLL. The test requires a separately observed reader EOF before player EOF, usable per-type queue observations, per-type cache endpoints within 2 ms of the independent packet table’s last DTS, and a cursor within one frame of the last video PTS. The audio-output clock must advance alongside video. In the short-audio cases it must become unavailable while video continues at least three seconds. An END_FILE reason is available only if an event actually arrived. The 22-second DLL deadline applies per opening.

## Run

Use Go from go.mod, FFmpeg/FFprobe with H.264 and AAC encoders, and Python 3.11 or newer. The narrow Windows CI job obtains and checks the official runtime. For a local Windows run set MYGO_LIBMPV_DLL to the already-verified absolute path of libmpv-2.dll.

```sh
go test -mod=readonly -tags mygo_experiment_mpv -count=1 -timeout=4m -v -run '^TestMixedExtent$' .
```

On Linux the same command runs the FFprobe and relay tests. The four pinned-DLL subtests explicitly skip. The [official release](https://github.com/mpv-player/mpv/releases/tag/v0.42.0) and [runner setup](../.github/actions/setup-mpv042/action.yml) identify both binary pins.

## Meaning of the observations

The DLL reports FFmpeg version `git-2026-11-04-baa68e6`. The probe requires the corresponding revision and the selected lavf/HLS path. FFmpeg reads from each needed child playlist and emits global EOF when none can return a packet. Reaching the final media sequence, and the child MOV reader finding no next indexed sample or root atom, are separate boundaries. A playlist declaration alone supplies neither packet timing nor proof of parser consumption. [HLS child read](https://github.com/FFmpeg/FFmpeg/blob/baa68e68b34e2de912eb7e94342cebd2545f05ed/libavformat/hls.c#L3106-L3126), [HLS return](https://github.com/FFmpeg/FFmpeg/blob/baa68e68b34e2de912eb7e94342cebd2545f05ed/libavformat/hls.c#L3316-L3338), [MOV sample selection](https://github.com/FFmpeg/FFmpeg/blob/baa68e68b34e2de912eb7e94342cebd2545f05ed/libavformat/mov.c#L12894-L12901).

The upstream tag resolves to mpv commit `b0841e8c4d156b8403dc1876c4cbd9011eb583f3`.

- `demuxer-cache-state/eof` exposes the demux reader flag. The demux loop sets it when reading yields no further packets or is interrupted. The lavf backend maps FFmpeg EOF, an interrupted read and persistent read errors to termination. HTTP completion is observed separately at the relay. EOF of a stored seek range has its own `eof-cached` flag. [Demux loop](https://github.com/mpv-player/mpv/blob/b0841e8c4d156b8403dc1876c4cbd9011eb583f3/demux/demux.c#L2427-L2460), [lavf packet read](https://github.com/mpv-player/mpv/blob/b0841e8c4d156b8403dc1876c4cbd9011eb583f3/demux/demux_lavf.c#L1765-L1785), [public properties](https://github.com/mpv-player/mpv/blob/b0841e8c4d156b8403dc1876c4cbd9011eb583f3/player/command.c#L1631-L1683).
- The `ts-per-stream` entries are grouped by **type** (audio/video/subtitle). `reader-pts` tracks the stream's packet-consumer base, updated on dequeue from DTS with PTS fallback. `cache-end` tracks the queue's timestamp for accepted packets. It can move backwards on a reset exceeding ten seconds. These values are media seconds. Network bytes, segment ordinals, final sample end and frame presentation each have separate meanings. Entries can disappear. The guest observer samples the node once per second and retains missingness. It can miss brief steps. [Dequeue](https://github.com/mpv-player/mpv/blob/b0841e8c4d156b8403dc1876c4cbd9011eb583f3/demux/demux.c#L2924-L2926), [enqueue](https://github.com/mpv-player/mpv/blob/b0841e8c4d156b8403dc1876c4cbd9011eb583f3/demux/demux.c#L2259-L2262), [per-type aggregation](https://github.com/mpv-player/mpv/blob/b0841e8c4d156b8403dc1876c4cbd9011eb583f3/demux/demux.c#L4895-L4928), [MyGo observation](../dependencies/mygo/ui/video/mpv_guest_windows_amd64.go).
- `audio-pts` estimates the playing position from the last written timestamp and audio-output delay. The property becomes unavailable when audio reaches its EOF state. `eof-reached` requires the player's audio and video states both to be EOF. It does not carry an END_FILE reason. [Audio clock](https://github.com/mpv-player/mpv/blob/b0841e8c4d156b8403dc1876c4cbd9011eb583f3/player/audio.c#L653-L666), [availability](https://github.com/mpv-player/mpv/blob/b0841e8c4d156b8403dc1876c4cbd9011eb583f3/player/command.c#L885-L894), [player EOF](https://github.com/mpv-player/mpv/blob/b0841e8c4d156b8403dc1876c4cbd9011eb583f3/player/command.c#L1526-L1535).

The controls distinguish a short available packet timeline from a long declared duration, and an abandoned transfer from the fate of a later reader. On a protected input, existing aggregate observations alone cannot decide whether short output originates in the supplied sample timeline, the HLS/fMP4 parser, or a response actually consumed by the parser. That distinction requires an authorized clear counterpart with independent endpoint evidence, or a provider-side aggregate. Repeating the same protected playback would leave the same ambiguity.
