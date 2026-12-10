"""Compare .m4s and .cmfv names for identical locally generated HLS fragments."""

import argparse
import json
from pathlib import Path
import re
import shutil
import subprocess
import tempfile


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("playlist", type=Path, help="generated fixture.py fMP4 media playlist")
    parser.add_argument("--ffmpeg", default="ffmpeg")
    args = parser.parse_args()
    playlist = args.playlist.resolve()
    manifest = playlist.read_text(encoding="utf-8")
    fragments = re.findall(r"(?m)^([A-Za-z0-9_-]+)\.m4s$", manifest)
    init = re.findall(r'(?m)^#EXT-X-MAP:URI="([A-Za-z0-9_-]+\.mp4)"$', manifest)
    if not fragments or len(init) != 1 or "#EXT-X-ENDLIST" not in manifest or "://" in manifest:
        parser.error("expected local generated fixture")
    for suffix in ("m4s", "cmfv"):
        with tempfile.TemporaryDirectory(prefix="fixture-suffix-") as scratch:
            temp = Path(scratch)
            shutil.copyfile(playlist.parent / init[0], temp / init[0])
            for name in fragments:
                shutil.copyfile(playlist.parent / f"{name}.m4s", temp / f"{name}.{suffix}")
            test = temp / "index.m3u8"
            test.write_text(re.sub(r"(?m)\.m4s$", "." + suffix, manifest), encoding="utf-8")
            result = subprocess.run([
                args.ffmpeg, "-v", "error", "-nostdin", "-xerror", "-i", str(test),
                "-map", "0:v:0", "-map", "0:a:0", "-t", "0.4", "-f", "null", "-",
            ], stdout=subprocess.DEVNULL, stderr=subprocess.PIPE, timeout=30)
            hint = "success"
            if result.returncode:
                hint = ("segment-extension-mismatch" if b"mismatches allowed extensions" in result.stderr.lower()
                        else "unclassified")
            print(json.dumps({"local_suffix": suffix, "stage": "input", "outcome": hint}))


if __name__ == "__main__":
    main()
