"""Generate a two-quality HLS fixture with the same clock and tone in each version."""

import argparse
from pathlib import Path
import shutil
import subprocess
import tempfile


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("output", type=Path)
    parser.add_argument("--font", required=True, type=Path, help="TrueType font for the burned-in clock")
    parser.add_argument("--seconds", type=int, default=120)
    args = parser.parse_args()
    if not 15 <= args.seconds <= 1800:
        parser.error("--seconds must be between 15 and 1800")
    if not args.font.is_file():
        parser.error("--font must point to a local TrueType font")

    output = args.output.resolve()
    output.mkdir(parents=True)
    master = ["#EXTM3U", "#EXT-X-VERSION:3", "#EXT-X-INDEPENDENT-SEGMENTS"]
    with tempfile.TemporaryDirectory() as work:
        shutil.copyfile(args.font, Path(work) / "clock.ttf")
        for variant, size, bitrate in (("low", "640x360", 550), ("high", "1280x720", 1800)):
            directory = output / variant
            directory.mkdir()
            label = "LOW" if variant == "low" else "HIGH"
            clock = (
                rf"drawtext=fontfile=clock.ttf:text='{label} %{{pts\:hms}}'"
                ":x=12:y=h-th-12:fontsize=h/13:fontcolor=white:box=1:boxcolor=black"
            )
            subprocess.run([
                "ffmpeg", "-hide_banner", "-loglevel", "error", "-nostdin",
                "-f", "lavfi", "-i", f"testsrc2=size={size}:rate=30",
                "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000",
                "-t", str(args.seconds), "-vf", clock,
                "-c:v", "libx264", "-preset", "ultrafast", "-threads", "2",
                "-b:v", f"{bitrate}k", "-maxrate", f"{bitrate}k", "-bufsize", f"{2 * bitrate}k",
                "-g", "60", "-sc_threshold", "0", "-pix_fmt", "yuv420p",
                "-c:a", "aac", "-b:a", "96k",
                "-f", "hls", "-hls_time", "2", "-hls_playlist_type", "vod", "-hls_flags", "independent_segments",
                "-hls_segment_filename", (directory / "seg%03d.ts").as_posix(),
                (directory / "index.m3u8").as_posix(),
            ], cwd=work, check=True)
            master.extend([
                f"#EXT-X-STREAM-INF:BANDWIDTH={(bitrate + 150) * 1000},RESOLUTION={size},FRAME-RATE=30",
                f"{variant}/index.m3u8",
            ])
    (output / "index.m3u8").write_text("\n".join(master) + "\n", encoding="ascii")


if __name__ == "__main__":
    main()
