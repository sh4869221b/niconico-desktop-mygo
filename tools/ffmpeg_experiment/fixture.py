"""Generate loopback-only HLS comparison material with synchronized flashes and tones."""

import argparse
from pathlib import Path
import subprocess


def encode(ffmpeg, root, name, color, size, fps):
    target = root / name
    target.mkdir()
    video = f"color=c={color}:s={size}:r={fps}:d=20"
    flash = "drawbox=color=white:t=fill:enable='lt(mod(t,1),0.1)'"
    tone = "aevalsrc=if(lt(mod(t\\,1)\\,0.1)\\,0.18*sin(2*PI*880*t)\\,0):s=48000:d=20"
    subprocess.run(
        [ffmpeg, "-v", "error", "-nostdin", "-f", "lavfi", "-i", video,
         "-f", "lavfi", "-i", tone, "-vf", flash, "-c:v", "libx264", "-preset", "veryfast",
         "-g", str(2*fps), "-sc_threshold", "0", "-pix_fmt", "yuv420p",
         "-c:a", "aac", "-b:a", "128k", "-f", "hls", "-hls_segment_type", "fmp4",
         "-hls_time", "2", "-hls_playlist_type", "vod", "index.m3u8"],
        check=True, cwd=target,
    )


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("output", type=Path, help="destination for new fixture subdirectories")
    parser.add_argument("--ffmpeg", default="ffmpeg",
                        help="FFmpeg with libx264, in PATH or at an absolute path")
    args = parser.parse_args()
    root = args.output.resolve()
    root.mkdir(parents=True, exist_ok=True)
    encode(args.ffmpeg, root, "high", "maroon", "1280x720", 60)
    encode(args.ffmpeg, root, "economy", "navy", "640x360", 30)
    (root / "index.m3u8").write_text(
        "#EXTM3U\n#EXT-X-VERSION:7\n"
        '#EXT-X-STREAM-INF:BANDWIDTH=2000000,RESOLUTION=1280x720,FRAME-RATE=60.000\n'
        "high/index.m3u8\n"
        '#EXT-X-STREAM-INF:BANDWIDTH=500000,RESOLUTION=640x360,FRAME-RATE=30.000\n'
        "economy/index.m3u8\n",
        encoding="ascii", newline="\n",
    )


if __name__ == "__main__":
    main()
