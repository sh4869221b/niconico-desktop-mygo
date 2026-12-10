"""Generate the unprotected, payload-identical EOS controls. No input URLs or media."""
import argparse
import hashlib
import math
from pathlib import Path
import struct
import subprocess
import tempfile
import zipfile

CASES = ("control", "rewind", "offset", "declaration")
TRACKS = ("video", "audio")
MASTER = ('#EXTM3U\n#EXT-X-VERSION:7\n'
          '#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="a",NAME="tone",DEFAULT=YES,AUTOSELECT=YES,URI="audio.m3u8"\n'
          '#EXT-X-STREAM-INF:BANDWIDTH=3500000,CODECS="avc1.64001f,mp4a.40.2",AUDIO="a"\nvideo.m3u8\n')


def boxes(data, start=0, end=None):
    end = len(data) if end is None else end
    while start < end:
        if end - start < 8:
            raise ValueError("short box")
        size, kind = struct.unpack_from(">I4s", data, start)
        if size < 8 or start + size > end:
            raise ValueError("unsupported generated box")
        yield kind, start + 8, start + size
        start += size


def children(data, path):
    bounds = [(0, len(data))]
    for kind in path:
        bounds = [(a, b) for left, right in bounds for k, a, b in boxes(data, left, right) if k == kind]
    if len(bounds) != 1:
        raise ValueError(f"expected one {path}")
    return bounds[0]


def timescale(init):
    a, b = children(init, (b"moov", b"trak", b"mdia", b"mdhd"))
    version = init[a]
    offset = {0: 12, 1: 20}[version]
    if a + offset + 4 > b:
        raise ValueError("short mdhd")
    return struct.unpack_from(">I", init, a + offset)[0]


def shift_fragment(original, scale, seconds):
    # Only the two declared clock fields change. No sample data, sample duration
    # or composition offset changes. Reject unfamiliar generated layouts.
    changed = bytearray(original)
    a, b = children(original, (b"moof", b"traf", b"tfdt"))
    s, e = children(original, (b"sidx",))
    if s+12 > e or scale <= 0 or struct.unpack_from(">I", original, s+8)[0] != scale:
        raise ValueError("unexpected sidx timescale")
    for start, end, pos in [(a, b, a+4), (s, e, s+12)]:
        fmt = {0: ">I", 1: ">Q"}[original[start]]
        if pos + struct.calcsize(fmt) > end:
            raise ValueError("truncated clock")
        value = struct.unpack_from(fmt, original, pos)[0] + seconds * scale
        struct.pack_into(fmt, changed, pos, value)
    return bytes(changed)


def generate(root):
    tracks = {}
    for track in TRACKS:
        folder = root / track
        folder.mkdir()
        cmd = ["ffmpeg", "-hide_banner", "-loglevel", "error", "-nostdin", "-filter_threads", "1", "-f", "lavfi", "-i"]
        if track == "video":
            colors = ("red", "blue", "lime", "yellow")
            marks = [f"drawbox=x=0:y=0:w=56:h=56:c={c}:t=fill:enable='gte(t,{3*i})*lt(t,{3*i+3})'" for i,c in enumerate(colors)]
            cmd += ["testsrc2=s=160x90:r=30:d=12", "-vf", ",".join(["scale=1280:720:flags=neighbor", *marks]),
                    "-c:v", "libx264", "-threads:v", "1", "-preset", "veryfast", "-crf", "32",
                    "-pix_fmt", "yuv420p", "-g", "60", "-keyint_min", "60", "-sc_threshold", "0"]
        else:
            cmd += ["aevalsrc=0.12*sin(2*PI*(330+55*floor(t/3))*t):s=48000:d=12", "-c:a", "aac", "-b:a", "80k"]
        cmd += ["-f", "hls", "-hls_segment_type", "fmp4", "-hls_time", "2" if track=="video" else "2.01",
                "-hls_list_size", "0", "-hls_segment_filename", "part%d.m4s", "local.m3u8"]
        subprocess.run(cmd, cwd=folder, check=True, timeout=60)
        files = sorted(folder.glob("part*.m4s"))
        if [f.name for f in files] != [f"part{i}.m4s" for i in range(6)]:
            raise ValueError("unexpected fragment count")
        durations = [float(l[8:].split(",")[0]) for l in (folder/"local.m3u8").read_text().splitlines() if l.startswith("#EXTINF:")]
        if len(durations) != 6 or abs(sum(durations)-12) > .08:
            raise ValueError("unexpected generated durations")
        init = (folder/"init.mp4").read_bytes()
        tracks[track] = (init, timescale(init), durations, [f.read_bytes() for f in files])
    return tracks


def build(out):
    with tempfile.TemporaryDirectory(prefix="mygo-eos-") as tmp:
        tracks = generate(Path(tmp))
        # Fixed metadata and names. Per-build FFmpeg byte variations are pinned
        # by the kit build, and the reader refuses another archive.
        with zipfile.ZipFile(out, "x") as z:
            def put(path, data):
                z.writestr(zipfile.ZipInfo(path, (1980, 1, 1, 0, 0, 0)), data, compress_type=zipfile.ZIP_DEFLATED, compresslevel=6)
            for case in CASES:
                put(f"{case}/master.m3u8", MASTER)
                for track, (init, scale, durations, fragments) in tracks.items():
                    ds = [d*(2 if case=="declaration" else 1) for d in durations]
                    header = (f"#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-TARGETDURATION:{math.ceil(max(ds))}\n"
                              f'#EXT-X-MEDIA-SEQUENCE:1\n#EXT-X-MAP:URI="{track}-init.mp4"\n')
                    lines = [header]
                    put(f"{case}/{track}-init.mp4", init)
                    for i, fragment in enumerate(fragments):
                        if i == 3:
                            lines.append("#EXT-X-DISCONTINUITY\n")
                        name = f"{track}-{i+1}.m4s"
                        delta = 64 if case=="offset" else -6 if case=="rewind" and i>=3 else 0
                        put(f"{case}/{name}", shift_fragment(fragment, scale, delta))
                        lines.append(f"#EXTINF:{ds[i]:.6f},\n{name}\n")
                    put(f"{case}/{track}.m3u8", "".join(lines)+"#EXT-X-ENDLIST\n")
    print(hashlib.sha256(out.read_bytes()).hexdigest())


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("archive", type=Path)
    build(parser.parse_args().archive)
