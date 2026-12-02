"""Generate a 72-second H.264/AAC HLS fixture with synchronized pulses."""

import argparse
from pathlib import Path
import subprocess


DURATION = 72
FPS = 60
VARIANTS = (("economy", 640, 360, 1_200_000), ("high", 1920, 1080, 6_000_000))


def make_fixture(root):
    root.mkdir()
    master = ["#EXTM3U", "#EXT-X-VERSION:6"]
    for name, width, height, bitrate in VARIANTS:
        target = root / name
        target.mkdir()
        # A white flash and 880 Hz pulse start together each second. The
        # border changes color every five seconds as a seek landmark.
        video_filter = (
            "drawbox=x=0:y=0:w=iw:h=ih:color=red:t=8:enable='lt(mod(t,10),5)',"
            "drawbox=x=0:y=0:w=iw:h=ih:color=blue:t=8:enable='gte(mod(t,10),5)',"
            "drawbox=x=iw/3:y=0:w=iw/3:h=ih/8:color=white:t=fill:enable='lt(mod(t,1),0.12)'"
        )
        subprocess.run(
            [
                "ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error",
                "-f", "lavfi", "-i", f"testsrc2=size={width}x{height}:rate={FPS}",
                "-f", "lavfi", "-i", r"aevalsrc=0.18*sin(2*PI*880*t)*lt(mod(t\,1)\,0.12):s=48000",
                "-t", str(DURATION), "-vf", video_filter, "-c:v", "libx264",
                "-preset", "veryfast", "-pix_fmt", "yuv420p", "-g", str(FPS * 2),
                "-keyint_min", str(FPS * 2), "-sc_threshold", "0",
                "-b:v", str(bitrate), "-maxrate", str(bitrate), "-bufsize", str(bitrate * 2),
                "-threads", "4", "-c:a", "aac", "-b:a", "96k",
                "-f", "hls", "-hls_time", "2", "-hls_playlist_type", "vod",
                "-hls_flags", "independent_segments",
                "-hls_segment_filename", str(target / "seg%03d.ts"), str(target / "index.m3u8"),
            ],
            check=True,
        )
        master.extend((
            f'#EXT-X-STREAM-INF:BANDWIDTH={int(bitrate * 1.25)},RESOLUTION={width}x{height},FRAME-RATE={FPS}.000',
            f"{name}/index.m3u8",
        ))
    (root / "master.m3u8").write_text("\n".join(master) + "\n", encoding="ascii")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("root", type=Path, help="new directory for the generated playlists and segments")
    make_fixture(parser.parse_args().root)
