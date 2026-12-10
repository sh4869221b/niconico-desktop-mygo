"""Generate loopback-only HLS comparison material with synchronized flashes and tones."""

import argparse
from pathlib import Path
import subprocess


def encode(ffmpeg, root, name, color, size, fps, offset_seconds=0):
    target = root / name
    target.mkdir(parents=True)
    video = f"color=c={color}:s={size}:r={fps}:d=20"
    flash = "drawbox=color=white:t=fill:enable='lt(mod(t,1),0.1)'"
    tone = rf"aevalsrc=if(lt(mod(t\,1)\,0.1)\,0.18*sin(2*PI*880*t)\,0):s=48000:d={20-offset_seconds}"
    subprocess.run(
        [ffmpeg, "-v", "error", "-nostdin", "-f", "lavfi", "-i", video,
         "-itsoffset", str(offset_seconds), "-f", "lavfi", "-i", tone, "-vf", flash, "-c:v", "libx264", "-preset", "veryfast",
         "-threads:v", "2", "-g", str(2*fps), "-sc_threshold", "0", "-pix_fmt", "yuv420p",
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
    for directory, delay in ((root, 0), (root / "offset", 0.25)):
        encode(args.ffmpeg, directory, "high", "maroon", "1280x720", 60, delay)
        encode(args.ffmpeg, directory, "economy", "navy", "640x360", 30, delay)


if __name__ == "__main__":
    main()
