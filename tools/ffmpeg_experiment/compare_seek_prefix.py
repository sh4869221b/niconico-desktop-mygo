"""Compare full-prefix and bounded-prefix seeking on the generated 180 s fMP4 fixture."""

import argparse
import hashlib
import json
from pathlib import Path
import re
import subprocess
import tempfile
import threading
import time


def probe(ffprobe, playlist, fields, *options):
    result = subprocess.check_output(
        [ffprobe, "-v", "error", *options, "-show_entries", fields, "-of", "json", str(playlist)],
        stderr=subprocess.DEVNULL,
        timeout=90,
    )
    return json.loads(result)


def read_fixture(playlist):
    lines = playlist.read_text(encoding="utf-8").splitlines()
    if not lines or lines[0] != "#EXTM3U" or lines[-1] != "#EXT-X-ENDLIST":
        raise ValueError("expected a finished local fMP4 media playlist")
    header, segments = [], []
    for line in lines[:-1]:
        if re.fullmatch(r"#EXT-X-MAP:URI=\"[A-Za-z0-9_.-]+\.mp4\"", line):
            header.append(line)
        elif re.fullmatch(r"#EXT-X-(VERSION|TARGETDURATION|MEDIA-SEQUENCE):\d+", line):
            header.append(line)
        elif line in ("#EXTM3U", "#EXT-X-PLAYLIST-TYPE:VOD", "#EXT-X-INDEPENDENT-SEGMENTS"):
            header.append(line)
        elif re.fullmatch(r"#EXTINF:[0-9.]+,", line):
            segments.append((line, None))
        elif re.fullmatch(r"[A-Za-z0-9_.-]+\.m4s", line) and segments and segments[-1][1] is None:
            segments[-1] = (segments[-1][0], line)
        else:
            raise ValueError("fixture has syntax outside the synthetic media playlist subset")
    if not segments or any(uri is None for _, uri in segments):
        raise ValueError("incomplete fixture")
    return header, segments


def make_tail(playlist, header, segments, target, destination):
    timestamp, index = 0.0, 0
    for i, (extinf, _) in enumerate(segments):
        if timestamp > target:
            break
        index = i
        timestamp += float(extinf.removeprefix("#EXTINF:").removesuffix(","))
    # Leave one segment of preroll. Keep original media fragments and init.
    skip = max(0, index - 1)
    if not skip:
        return 0
    result = []
    for line in header:
        if line.startswith("#EXT-X-MEDIA-SEQUENCE:"):
            line = f"#EXT-X-MEDIA-SEQUENCE:{int(line.split(':', 1)[1]) + skip}"
        elif line.startswith("#EXT-X-MAP:"):
            name = line.split('"')[1]
            (destination.parent / name).hardlink_to(playlist.parent / name)
        result.append(line)
    for extinf, name in segments[skip:]:
        (destination.parent / name).hardlink_to(playlist.parent / name)
        result.extend((extinf, name))
    result.append("#EXT-X-ENDLIST")
    destination.write_text("\n".join(result) + "\n", encoding="utf-8")
    return skip


def run_signature(ffmpeg, playlist, origin, at, audio):
    common = [ffmpeg, "-v", "error", "-nostdin", "-xerror", "-copyts", "-itsoffset",
              str(-origin), "-i", str(playlist)]
    if audio:
        args = ["-map", "0:a:0", "-af", f"atrim=start={at},asetpts=PTS-{at}/TB,aresample=async=1000:first_pts=0",
                "-ac", "2", "-ar", "48000", "-c:a", "pcm_s16le", "-f", "s16le"]
    else:
        args = ["-map", "0:v:0", "-vf", f"trim=start={at},setpts=PTS-{at}/TB,fps=60:start_time=0,format=nv12",
                "-c:v", "rawvideo", "-threads:v", "1", "-f", "framemd5"]
    start = time.monotonic()
    first = None
    count = 0
    digest = hashlib.sha256()
    with subprocess.Popen(common + args + ["pipe:1"], stdout=subprocess.PIPE, stderr=subprocess.DEVNULL) as proc:
        timeout = threading.Timer(90, proc.kill)
        timeout.start()
        try:
            if audio:
                for blob in iter(lambda: proc.stdout.read1(8192), b""):
                    first = first or time.monotonic()
                    count += len(blob)
                    digest.update(blob)
                if count % 4:
                    raise ValueError("partial PCM frame")
                count //= 4
            else:
                for row in proc.stdout:
                    if not row.startswith(b"#"):
                        first = first or time.monotonic()
                        count += 1
                        digest.update(row)
            if proc.wait(timeout=90) or first is None:
                raise ValueError("FFmpeg did not finish with a nonempty stream")
        finally:
            timeout.cancel()
            if proc.poll() is None:
                proc.kill()
    return (count, digest.hexdigest()), round(1000 * (first - start), 3)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("playlist", type=Path, help="generated long/high or long-offset/high index.m3u8")
    parser.add_argument("--ffmpeg", default="ffmpeg")
    parser.add_argument("--ffprobe", default="ffprobe")
    parser.add_argument("--targets", type=float, nargs="+", default=[1.75, 11.25, 176.75])
    args = parser.parse_args()
    if any(not 0 < target < 180 for target in args.targets):
        parser.error("targets must lie inside the 180 s fixture")
    playlist = args.playlist.resolve()
    header, segments = read_fixture(playlist)
    origin = float(probe(args.ffprobe, playlist, "format=start_time")["format"]["start_time"])
    compatible = True
    for target in args.targets:
        # Same filesystem allows links to the exact fixture bytes without copying media.
        with tempfile.TemporaryDirectory(dir=playlist.parent, prefix="seek-tail-") as scratch:
            tail = Path(scratch) / "tail.m3u8"
            skipped = make_tail(playlist, header, segments, target, tail)
            if not skipped:
                print(json.dumps({"at": target, "segments_skipped": 0, "result": "keep-full-prefix"}))
                continue
            first_packet = probe(args.ffprobe, tail, "packet=flags", "-select_streams", "v:0", "-read_intervals", "%+#4")
            independent = bool(first_packet.get("packets")) and "K" in first_packet["packets"][0]["flags"]
            if not independent:
                print(json.dumps({"at": target, "segments_skipped": skipped, "result": "reject-prefix"}))
                compatible = False
                continue
            for audio in (False, True):
                full, full_ms = run_signature(args.ffmpeg, playlist, origin, target, audio)
                cropped, tail_ms = run_signature(args.ffmpeg, tail, origin, target, audio)
                matches = full == cropped
                print(json.dumps({"at": target, "kind": "pcm" if audio else "frame_pts_and_pixels",
                                  "segments_skipped": skipped, "full_count": full[0], "tail_count": cropped[0],
                                  "full_sha256": full[1], "tail_sha256": cropped[1], "equivalent": matches,
                                  "first_full_ms": full_ms, "first_tail_ms": tail_ms}))
                compatible &= matches
    return int(not compatible)


if __name__ == "__main__":
    raise SystemExit(main())
