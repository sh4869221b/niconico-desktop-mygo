"""Exercise a bounded, generated A/V HLS VOD through FFprobe and optional libmpv."""

import argparse
from collections import Counter
from contextlib import contextmanager
import ctypes as c
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
from pathlib import Path
import re
import subprocess
import tempfile
import threading
import time

TRACKS = ("video", "audio")
CASES = ("balanced", "short-video", "short-both", "timestamp-reset")


def generate(root):
    for track, codec in (
        ("video", ["-f", "lavfi", "-i", "testsrc2=s=160x90:r=15",
                   "-c:v", "libx264", "-g", "30", "-sc_threshold", "0"]),
        ("audio", ["-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000",
                   "-c:a", "aac"]),
    ):
        folder = root / track
        folder.mkdir()
        subprocess.run(
            ["ffmpeg", "-nostdin", "-loglevel", "error", *codec, "-t", "12",
             "-f", "hls", "-hls_segment_type", "fmp4", "-hls_time", "2",
             "-hls_list_size", "0", "-hls_segment_filename", "part%d.m4s", "media.m3u8"],
            cwd=folder, check=True, timeout=20, capture_output=True,
        )


def fixture(root, case):
    assets = {}
    assets["/master.m3u8"] = (None, b"""#EXTM3U
#EXT-X-VERSION:7
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="a",NAME="sine",DEFAULT=YES,AUTOSELECT=YES,URI="audio.m3u8"
#EXT-X-STREAM-INF:BANDWIDTH=160000,CODECS="avc1.64000A,mp4a.40.2",AUDIO="a"
video.m3u8
""")
    counts = {}
    for track in TRACKS:
        folder = root / track
        parts = sorted(folder.glob("part*.m4s"), key=lambda p: int(p.stem[4:]))
        # FFmpeg can write one tiny AAC tail fragment at 12 s. Omit it in all cases.
        if len(parts) < 6:
            raise RuntimeError("fixture generation did not produce six fragments")
        parts = parts[:6]
        if case == "short-both" or case == "short-video" and track == "video":
            parts = parts[:3]
        if case == "timestamp-reset":
            parts = parts[:3] * 2
        counts[track] = len(parts)
        seconds = 12 // len(parts)
        lines = ["#EXTM3U", "#EXT-X-VERSION:7", f"#EXT-X-TARGETDURATION:{seconds}",
                 "#EXT-X-MEDIA-SEQUENCE:1", f'#EXT-X-MAP:URI="{track}-init.mp4"']
        assets[f"/{track}-init.mp4"] = (None, (folder / "init.mp4").read_bytes())
        for ordinal, part in enumerate(parts, 1):
            if case == "timestamp-reset" and ordinal == 4:
                lines.append("#EXT-X-DISCONTINUITY")
            name = f"{track}-{ordinal}.m4s"
            lines.extend((f"#EXTINF:{seconds},", name))
            assets["/" + name] = ((track, ordinal), part.read_bytes())
        lines.append("#EXT-X-ENDLIST")
        assets[f"/{track}.m3u8"] = (None, ("\n".join(lines) + "\n").encode())
    return assets, counts


@contextmanager
def serve(assets):
    completed = Counter()
    lock = threading.Lock()

    class Handler(BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass

        def do_GET(self):
            if self.path not in assets:
                self.send_error(404)
                return
            identity, data = assets[self.path]
            last = len(data) - 1
            start, end, status = 0, last, 200
            requested = self.headers.get("Range")
            if requested is not None:
                match = re.fullmatch(r"bytes=(\d+)-(\d*)", requested)
                if match:
                    start = int(match[1])
                    end = min(int(match[2]), last) if match[2] else last
                if not match or start > end:
                    self.send_response(416)
                    self.send_header("Content-Range", f"bytes */{len(data)}")
                    self.send_header("Content-Length", "0")
                    self.end_headers()
                    return
                status = 206
            self.send_response(status)
            if status == 206:
                self.send_header("Content-Range", f"bytes {start}-{end}/{len(data)}")
            self.send_header("Content-Length", str(end - start + 1))
            self.end_headers()
            try:
                self.wfile.write(data[start:end + 1])
            except OSError:
                return
            if identity and (start, end) == (0, last):
                with lock:
                    completed[identity] += 1

    with ThreadingHTTPServer(("127.0.0.1", 0), Handler) as server:
        worker = threading.Thread(target=server.serve_forever, daemon=True)
        worker.start()
        try:
            yield f"http://127.0.0.1:{server.server_port}/master.m3u8", completed
        finally:
            server.shutdown()
            worker.join()


def ffprobe(url):
    output = subprocess.run(
        ["ffprobe", "-v", "error", "-show_packets", "-show_streams", "-show_format",
         "-show_entries", "stream=index,codec_type:packet=stream_index,pts_time,dts_time,duration_time:format=duration",
         "-of", "json", url], check=True, capture_output=True, timeout=15,
    )
    data = json.loads(output.stdout)
    extent = {}
    for stream in data["streams"]:
        packets = [p for p in data["packets"]
                   if p["stream_index"] == stream["index"] and "pts_time" in p]
        first = min(float(p["pts_time"]) for p in packets)
        end = max(float(p["pts_time"]) + float(p.get("duration_time", 0)) for p in packets)
        dts = [float(p["dts_time"]) for p in packets if "dts_time" in p]
        extent[stream["codec_type"]] = {
            "packet_count": len(packets), "first_pts": first, "end_pts": round(end, 6),
            "dts_rewinds_over_250ms": sum(a - b > 0.25 for a, b in zip(dts, dts[1:])),
        }
    return {"container_duration": float(data["format"]["duration"]), "packet_extent": extent}


class MPVEvent(c.Structure):
    _fields_ = [("id", c.c_int), ("error", c.c_int), ("cookie", c.c_uint64), ("data", c.c_void_p)]


class MPVEndFile(c.Structure):
    _fields_ = [("reason", c.c_int), ("error", c.c_int)]


class MPVNode(c.Structure):
    pass


class MPVNodeList(c.Structure):
    _fields_ = [("count", c.c_int), ("values", c.POINTER(MPVNode)), ("keys", c.POINTER(c.c_char_p))]


class MPVNodeValue(c.Union):
    _fields_ = [("flag", c.c_int), ("number", c.c_int64), ("seconds", c.c_double),
                ("text", c.c_char_p), ("list", c.POINTER(MPVNodeList))]


MPVNode._fields_ = [("value", MPVNodeValue), ("kind", c.c_int)]


def node_fields(node):
    if node.kind != 8 or not node.value.list:
        return {}
    mapped = node.value.list.contents
    return {mapped.keys[i]: mapped.values[i] for i in range(mapped.count)}


def node_value(fields, key, kind, value):
    item = fields.get(key)
    return getattr(item.value, value) if item is not None and item.kind == kind else None


def libmpv(path, url):
    lib = c.CDLL(str(Path(path).resolve()))

    def bind(name, restype, *args):
        func = getattr(lib, "mpv_" + name)
        func.restype = restype
        func.argtypes = args
        return func

    handle = bind("create", c.c_void_p)()
    option = bind("set_option_string", c.c_int, c.c_void_p, c.c_char_p, c.c_char_p)
    init = bind("initialize", c.c_int, c.c_void_p)
    command = bind("command", c.c_int, c.c_void_p, c.POINTER(c.c_char_p))
    event = bind("wait_event", c.POINTER(MPVEvent), c.c_void_p, c.c_double)
    get = bind("get_property", c.c_int, c.c_void_p, c.c_char_p, c.c_int, c.c_void_p)
    free = bind("free_node_contents", None, c.POINTER(MPVNode))
    destroy = bind("terminate_destroy", None, c.c_void_p)
    if not handle:
        raise RuntimeError("libmpv could not create a client")

    def number(key, fmt, value_type):
        value = value_type()
        if get(handle, key.encode(), fmt, c.byref(value)) >= 0:
            return value.value
        return None

    def clocks():
        return {key: number(key, 5, c.c_double)
                for key in ("duration", "time-pos", "audio-pts")}

    def cache_state():
        node = MPVNode()
        if get(handle, b"demuxer-cache-state", 6, c.byref(node)) < 0:
            return None
        try:
            fields = node_fields(node)
            cache = {"reader_eof": node_value(fields, b"eof", 3, "flag"),
                     "forward_bytes": node_value(fields, b"fw-bytes", 4, "number")}
            streams = node_value(fields, b"ts-per-stream", 7, "list")
            if streams:
                for i in range(streams.contents.count):
                    track = node_fields(streams.contents.values[i])
                    kind = node_value(track, b"type", 1, "text")
                    if kind in (b"audio", b"video"):
                        cache[kind.decode()] = {key: node_value(track, key.encode(), 5, "seconds")
                                                for key in ("reader-pts", "cache-end")}
            return cache
        finally:
            free(c.byref(node))

    try:
        for key, value in {"config": "no", "ytdl": "no", "load-scripts": "no", "terminal": "no",
                           "ao": "null", "vo": "null", "hwdec": "no", "keep-open": "yes", "speed": "4"}.items():
            if option(handle, key.encode(), value.encode()) < 0:
                raise RuntimeError("libmpv rejected fixture option " + key)
        if init(handle) < 0 or command(handle, (c.c_char_p * 3)(b"loadfile", url.encode(), None)) < 0:
            raise RuntimeError("libmpv could not load the fixture")
        start = time.monotonic()
        first_cache_eof = None
        last_audio_pts = None
        latest_cache = None
        next_sample = start
        while time.monotonic() - start < 12:
            ev = event(handle, 0.025).contents
            if ev.id == 7 and ev.data:
                end = c.cast(ev.data, c.POINTER(MPVEndFile)).contents
                return {"end_file_reason": end.reason, "end_file_error": end.error, **clocks()}
            if time.monotonic() >= next_sample:
                next_sample += 0.1
                latest_cache = cache_state()
                sample_clocks = clocks()
                if sample_clocks["audio-pts"] is not None:
                    last_audio_pts = sample_clocks["audio-pts"]
                if first_cache_eof is None and latest_cache and latest_cache["reader_eof"]:
                    first_cache_eof = {**sample_clocks, **latest_cache,
                                       "observed_seconds": round(time.monotonic() - start, 3)}
            if number("eof-reached", 3, c.c_int):
                return {"eof_reached": True, "first_cache_eof": first_cache_eof,
                        "latest_cache": latest_cache, "last_audio_pts": last_audio_pts, **clocks()}
        raise RuntimeError("libmpv fixture timed out without an EOF observation")
    finally:
        destroy(handle)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--libmpv", help="path to an existing compatible host libmpv")
    parser.add_argument("--case", choices=CASES, action="append")
    args = parser.parse_args()
    summaries = {}
    with tempfile.TemporaryDirectory(prefix="mygo-hls-demux-") as directory:
        root = Path(directory)
        generate(root)
        for case in args.case or CASES:
            assets, counts = fixture(root, case)
            result = {"declared_seconds_per_track": 12, "declared_segments": counts}
            clients = [("ffprobe", ffprobe)]
            if args.libmpv:
                clients.append(("libmpv", lambda url: libmpv(args.libmpv, url)))
            for label, run in clients:
                with serve(assets) as (url, completed):
                    observation = run(url)
                observation["complete_http_requests"] = {
                    track: sum(n for (kind, _), n in completed.items() if kind == track) for track in TRACKS
                }
                observation["distinct_complete_ordinals"] = {
                    track: sorted(i for (kind, i) in completed if kind == track) for track in TRACKS
                }
                result[label] = observation
            summaries[case] = result
    print(json.dumps(summaries, indent=2, allow_nan=False))


if __name__ == "__main__":
    main()
