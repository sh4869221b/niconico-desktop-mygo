"""Generate one local HLS fixture with a video-only frame serial."""

import argparse
import hashlib
import json
from pathlib import Path
import subprocess


DURATION = 30
FPS = 60
WIDTH, HEIGHT = 1920, 1080
BITRATE = 6_000_000
FIXTURE_RATES = (30, 60)


def hold_frames(fps):
    first = 10 * fps
    return {"first": first, "last": first + fps // 5 - 1, "replacement": first - 1}


HOLD = hold_frames(FPS)


def marker_filters():
    # Sixteen cells. White guards at the edges, one black guard, then 13
    # little-endian bits. The second row contains the complementary bits.
    # Keep this in the bottom of the movie, away from the scrolling comments.
    filters = ["drawbox=x=iw/8:y=ih*7/8:w=iw/2:h=ih/8:color=black:t=fill"]
    for y, inverse in (("ih*7/8", False), ("ih*15/16", True)):
        for col in (0, 15, *range(2, 15)):
            spec = f"drawbox=x=iw*{4 + col}/32:y={y}:w=iw/32:h=ih/20:color=white:t=fill"
            if 2 <= col <= 14:
                predicate = "eq" if inverse else "gt"
                spec += f":enable='{predicate}(bitand(n,{1 << (col - 2)}),0)'"
            filters.append(spec)
    return ",".join(filters)


def make_fixture(root, hold=False, fps=FPS):
    if fps not in FIXTURE_RATES:
        raise ValueError("unsupported fixture cadence")
    root.mkdir()
    vf = marker_filters()
    directory = root / "high"
    directory.mkdir()
    filters = ["-vf", vf]
    if hold:
        treatment = hold_frames(fps)
        first, last, replacement = (treatment[k] for k in ("first", "last", "replacement"))
        filters = ["-filter_complex", f"[0:v]{vf},split[v][reference];"
                   f"[v][reference]freezeframes=first={first}:last={last}:replace={replacement}[out]",
                   "-map", "[out]", "-map", "1:a"]
    subprocess.run([
        "ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error",
        "-f", "lavfi", "-i", f"testsrc2=size={WIDTH}x{HEIGHT}:rate={fps}",
        "-f", "lavfi", "-i", r"aevalsrc=0.12*sin(2*PI*220*t)+0.08*sin(2*PI*880*t)*lt(mod(t\,1)\,0.08):s=48000",
        "-t", str(DURATION), *filters, "-c:v", "libx264", "-preset", "veryfast",
        "-pix_fmt", "yuv420p", "-g", str(fps * 2), "-keyint_min", str(fps * 2), "-sc_threshold", "0",
        "-b:v", str(BITRATE), "-maxrate", str(BITRATE), "-bufsize", str(BITRATE * 2), "-threads", "4",
        "-c:a", "aac", "-b:a", "96k", "-f", "hls", "-hls_time", "2", "-hls_playlist_type", "vod",
        "-hls_flags", "independent_segments", "-hls_segment_filename", str(directory / "seg%03d.ts"),
        str(directory / "index.m3u8"),
    ], check=True)
    master = (
        b"#EXTM3U\n#EXT-X-VERSION:6\n"
        + f"#EXT-X-STREAM-INF:BANDWIDTH=7500000,RESOLUTION=1920x1080,FRAME-RATE={fps}.000\n".encode("ascii")
    )
    (root / "master.m3u8").write_bytes(master + b"high/index.m3u8\n")
    # The unchanged fixture entry requires this pathname. It advertises
    # the same stream, so the comparison asset has just one representation.
    (root / "economy").mkdir()
    (root / "economy" / "index.m3u8").write_bytes(master + b"../high/index.m3u8\n")
    files = {
        f.relative_to(root).as_posix(): hashlib.sha256(f.read_bytes()).hexdigest()
        for f in sorted(root.rglob("*")) if f.is_file()
    }
    receipt = {"schema": "mygo-fixed-high-fixture-v1", "native_size": [WIDTH, HEIGHT],
               "frame_rate": fps, "duration_seconds": DURATION, "sha256": files}
    if hold:
        receipt["video_hold"] = hold_frames(fps)
    (root / "fixture-sha256.json").write_text(json.dumps(receipt, indent=2) + "\n", encoding="utf-8")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("root", type=Path, help="new local output directory")
    parser.add_argument("--fps", type=int, choices=FIXTURE_RATES, default=FPS)
    parser.add_argument("--hold200", action="store_true", help="replace a fixed 200 ms of video while leaving AAC continuous")
    args = parser.parse_args()
    make_fixture(args.root, args.hold200, args.fps)
