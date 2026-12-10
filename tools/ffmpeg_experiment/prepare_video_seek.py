"""Certify bounded video seek windows for the local synthetic MyGo fixture."""

import argparse
from fractions import Fraction
import hashlib
import json
from pathlib import Path
import subprocess
import tempfile

from compare_seek_prefix import make_tail, probe, read_fixture


def avc_idr(ffprobe, playlist):
    video = probe(ffprobe, playlist, "stream=codec_name,codec_tag_string,nal_length_size",
                  "-select_streams", "v:0")["streams"][0]
    if video["codec_name"] != "h264" or video["codec_tag_string"] != "avc1" or int(video["nal_length_size"]) != 4:
        return False
    packets = probe(ffprobe, playlist, "packet=flags,data", "-select_streams", "v:0",
                    "-read_intervals", "%+#16", "-show_data").get("packets", [])
    if not packets or "K" not in packets[0]["flags"]:
        return False
    # FFprobe's hex column is separated from the printable column by two spaces.
    columns = [row.split(": ", 1)[1].split("  ", 1)[0] for row in packets[0]["data"].splitlines() if row]
    data = bytes.fromhex(" ".join(columns))
    return is_idr_access_unit(data)


def is_idr_access_unit(data):
    idr = False
    while data:
        if len(data) < 5:
            return False
        size = int.from_bytes(data[:4], byteorder="big")
        if not 0 < size <= len(data) - 4:
            return False
        nal_header = data[4]
        nal = nal_header & 31
        if nal_header & 128 or nal not in (5, 6, 7, 8, 9, 12):
            return False
        idr |= nal == 5
        data = data[4 + size:]
    return idr


def signature(ffmpeg, playlist, origin, milliseconds):
    seconds = f"{milliseconds / 1000:.3f}"
    data = subprocess.check_output([
        ffmpeg, "-v", "error", "-nostdin", "-xerror", "-copyts", "-itsoffset", origin,
        "-i", str(playlist), "-map", "0:v:0", "-vf", "trim=start=" + seconds,
        "-fps_mode", "passthrough", "-enc_time_base", "filter", "-frames:v", "8",
        "-pix_fmt", "nv12", "-threads:v", "1", "-c:v", "rawvideo", "-f", "framemd5", "pipe:1",
    ], stderr=subprocess.DEVNULL, timeout=90).decode("ascii")
    time_base = next(line.split()[-1] for line in data.splitlines() if line.startswith("#tb "))
    rows = [line for line in data.splitlines() if line and not line.startswith("#")]
    if len(rows) != 8:
        raise ValueError("insufficient retained video")
    timestamps = [int(row.split(",")[2]) for row in rows]
    tick = Fraction(time_base)
    if (timestamps[0] * tick < Fraction(milliseconds, 1000)
            or any(b <= a for a, b in zip(timestamps, timestamps[1:]))):
        raise ValueError("unexpected retained video timestamps")
    return {"first_pts": timestamps[0], "time_base": time_base,
            "frames_sha256": hashlib.sha256("\n".join(rows).encode("ascii")).hexdigest()}


def build_plan(ffmpeg, ffprobe, playlist):
    header, segments = read_fixture(playlist)
    if header.count("#EXT-X-INDEPENDENT-SEGMENTS") != 1 or header.count("#EXT-X-PLAYLIST-TYPE:VOD") != 1:
        raise ValueError("fixture must declare independent VOD segments")
    maps = [line.split('"')[1] for line in header if line.startswith("#EXT-X-MAP:")]
    if len(maps) != 1:
        raise ValueError("expected one immutable fMP4 initialization segment")
    manifest = playlist.read_bytes()
    names = [*maps, *(name for _, name in segments)]
    if len(set(names)) != len(names):
        raise ValueError("fixture reuses a segment URI")
    files = {}
    total = 0
    for name in names:
        resource = playlist.parent / name
        if resource.is_symlink():
            raise ValueError("fixture resources must be local regular files")
        total += resource.stat().st_size
        if total > 16 << 20:
            raise ValueError("fixture exceeds the offline snapshot limit")
        files[name] = hashlib.sha256(resource.read_bytes()).hexdigest()
    start = probe(ffprobe, playlist, "format=start_time")["format"]["start_time"]
    origin = f"{-float(start):.6f}"
    points = []
    for at in (0, 11250, 176750):
        with tempfile.TemporaryDirectory(dir=playlist.parent, prefix="video-proof-") as scratch:
            tail = Path(scratch) / "tail.m3u8"
            skipped = make_tail(playlist, header, segments, at / 1000, tail)
            if at and not skipped:
                raise ValueError("fixture is too short for the desired comparison")
            if skipped and not avc_idr(ffprobe, tail):
                raise ValueError("candidate first access unit is not an independent H.264 IDR")
            reference = signature(ffmpeg, playlist, origin, at)
            if skipped and reference != signature(ffmpeg, tail, origin, at):
                raise ValueError("candidate changed retained first PTS or frame hashes")
            points.append({"at_ms": at, "skipped": skipped, **reference})
            print(json.dumps({"event": "retained-video-equivalent", "at_ms": at, "skipped": skipped, **reference}))
    return {"version": 1, "origin": origin, "manifest_sha256": hashlib.sha256(manifest).hexdigest(),
            "files": files, "points": points}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("playlist", type=Path, help="local synthetic 180 s media playlist produced with --certified-seek-source")
    parser.add_argument("--ffmpeg", default="ffmpeg")
    parser.add_argument("--ffprobe", default="ffprobe")
    args = parser.parse_args()
    playlist = args.playlist.resolve()
    output = playlist.with_name("video-seek-plan.json")
    output.unlink(missing_ok=True)
    plan = build_plan(args.ffmpeg, args.ffprobe, playlist)
    with tempfile.NamedTemporaryFile(dir=playlist.parent, delete=False, mode="w", encoding="utf-8") as staging:
        json.dump(plan, staging)
    Path(staging.name).replace(output)


if __name__ == "__main__":
    main()
