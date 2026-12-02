# HLS transfer coverage and demux timeline

Run the local fixture with Python 3, FFmpeg with libx264, and FFprobe. It generates separate fMP4 audio and video using a temporary directory, serves only fixture resources on 127.0.0.1, and prints aggregate counts and clocks.

```sh
python3 verification/backend-comparison/hls_demux_fixture.py
python3 verification/backend-comparison/hls_demux_fixture.py --libmpv /absolute/path/to/libmpv.so.2
```

All cases declare a 12 s VOD for both tracks. The balanced case supplies continuous 12 s timestamps. The short-video case advertises 12 s of video while supplying about 6 s, with audio still reaching 12 s. The short-both case supplies about 6 s on each track. The timestamp-reset case serves all six distinct fragment ordinals for each track but repeats the first three fragments' timestamps after an explicit discontinuity. Check FFprobe's packet counts, end PTS and DTS rewinds against libmpv's duration, playback cursor, demux reader EOF, and last observed audio PTS. The optional headless libmpv run uses software decoding, null outputs and accelerated playback. It leaves cache options at the library defaults. It supplies no measurement of Windows presentation, audible timing or guest delivery.

For a separately authorized Windows observation, build with `mygo_experiment_mpv,mygo_compare_native_ui` and use the isolated guest startup in [the guest protocol](AppOutput-Native-Guest-Run.md). Set `MYGO_COMPARE_NATIVE_TERMINAL=1` for the local receipt and `MYGO_COMPARE_NATIVE_CACHE=1` to add libmpv sampling. The latter queues at most one asynchronous cache-state query per second and keeps a fixed number of milestones. Reply latency includes scheduling and is recorded separately from playback clocks.

1. Use `playlist_transfer_coverage` to check which media sequence ordinals have at least one complete matched GET for each track class. Known-length 200 responses for whole resources and exact 206 spans can establish transfer coverage. An open request qualifies only when the returned span satisfies the declared segment. Ambiguous matches, unknown lengths, and partial spans stay unverified. Missing intervals describe the receipt's evidence. It may have seen other fetches. Check coverage, registry and interval flags before treating counts as complete. A completed transfer establishes bytes accepted by the relay writer under HTTP framing. It provides no packet timestamp or proof of use by the player.
2. Compare the early `first_reader_eof` and its forward bytes with the observed player EOF and the late demux snapshot. Read audio and video `cache-end` and `reader-pts` separately. If both cache timelines end early with stock libmpv already at reader EOF, investigate the demux and upstream media timeline. If valid per-track cache timestamps extend well beyond playback EOF on a common timeline, investigate the downstream queues, clocks and output. Missing or incomparable cache estimates leave attribution unknown. Reader EOF can also follow repeated packet errors.
3. Use `last_audio_pts_ms` for the last available libmpv audio-output estimate. `video_gpu_writes` uses the existing D3D write counter and supplies no per-frame timestamp. Keep the EOF property, END_FILE event, and close observations separate. These fields do not measure physical display or sound.

The receipts contain numbers, booleans, and fixed track and status labels. The relay uses an internal authorization token to associate a request with a playlist segment and leaves it out of the receipt. Keep Windows receipts local.
