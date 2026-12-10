"""Generate loopback-only HLS comparison material with synchronized flashes and tones."""

import argparse
from pathlib import Path
import subprocess


def encode(ffmpeg, root, name, color, size, fps, offset_seconds=0, video_only=False,
           duration=20, tone_amplitude=0.18, certify_seek=False):
    target = root / name
    target.mkdir(parents=True)
    video = f"color=c={color}:s={size}:r={fps}:d={duration}"
    flash = "drawbox=color=white:t=fill:enable='lt(mod(t,1),0.1)'"
    tone = rf"aevalsrc=if(lt(mod(t\,1)\,0.1)\,{tone_amplitude}*sin(2*PI*880*t)\,0):s=48000:d={duration-offset_seconds}"
    segment_seconds = 3 if duration > 20 else 2
    if duration > 20:
        flash = "drawbox=color=blue:t=fill:enable='gte(t,177)'," + flash
    audio_input = [] if video_only else ["-itsoffset", str(offset_seconds), "-f", "lavfi", "-i", tone]
    audio_output = ["-an"] if video_only else ["-c:a", "aac", "-b:a", "128k"]
    seek_options = ["-x264-params", "open-gop=0", "-hls_flags", "independent_segments"] if certify_seek else []
    subprocess.run(
        [ffmpeg, "-v", "error", "-nostdin", "-f", "lavfi", "-i", video,
         *audio_input, "-vf", flash, "-c:v", "libx264", "-preset", "veryfast",
         "-threads:v", "2", "-g", str(segment_seconds * fps), "-sc_threshold", "0", "-pix_fmt", "yuv420p",
         *audio_output, "-f", "hls", "-hls_segment_type", "fmp4", *seek_options,
         "-hls_time", str(segment_seconds), "-hls_playlist_type", "vod", "index.m3u8"],
        check=True, cwd=target,
    )


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("output", type=Path, help="destination for new fixture subdirectories")
    parser.add_argument("--ffmpeg", default="ffmpeg",
                        help="FFmpeg with libx264, in PATH or at an absolute path")
    parser.add_argument("--tone-amplitude", type=float, default=0.18,
                        help="normalized peak amplitude for the synthetic 880 Hz tone (default: 0.18)")
    kind = parser.add_mutually_exclusive_group()
    kind.add_argument("--video-only", action="store_true", help="generate the same 20 s pictures without an audio stream")
    kind.add_argument("--long", action="store_true", help="generate a 180 s A/V fixture with a frame change at 177 s")
    kind.add_argument("--avsync-long", action="store_true", help="generate both 180 s 0 and +250 ms A/V fixtures")
    parser.add_argument("--certified-seek-source", action="store_true", help="declare independent closed-GOP segments for offline proof")
    args = parser.parse_args()
    if not 0 < args.tone_amplitude <= 1:
        parser.error("--tone-amplitude must be positive and at most 1")
    root = args.output.resolve()
    root.mkdir(parents=True, exist_ok=True)
    if args.avsync_long:
        sets, duration = [(root / "long", 0), (root / "long-offset", 0.25)], 180
    elif args.long:
        sets, duration = [(root / "long", 0)], 180
    elif args.video_only:
        sets, duration = [(root / "silent", 0)], 20
    else:
        sets, duration = [(root, 0), (root / "offset", 0.25)], 20
    for directory, delay in sets:
        encode(args.ffmpeg, directory, "high", "maroon", "1280x720", 60, delay, args.video_only, duration, args.tone_amplitude, args.certified_seek_source)
        encode(args.ffmpeg, directory, "economy", "navy", "640x360", 30, delay, args.video_only, duration, args.tone_amplitude, args.certified_seek_source)


if __name__ == "__main__":
    main()
