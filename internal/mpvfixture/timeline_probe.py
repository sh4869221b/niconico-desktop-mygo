"""Generated fixture test only: observe EOF and two independent clocks in the pinned Windows DLL."""
import ctypes as c
import hashlib
import json
from pathlib import Path
import sys
import time


class Event(c.Structure):
    _fields_ = [("event_id", c.c_int), ("error", c.c_int), ("userdata", c.c_uint64), ("data", c.c_void_p)]


class EndFile(c.Structure):
    _fields_ = [("reason", c.c_int), ("error", c.c_int)]


class Node(c.Structure):
    pass


class NodeList(c.Structure):
    _fields_ = [("count", c.c_int), ("values", c.POINTER(Node)), ("keys", c.POINTER(c.c_char_p))]


class Value(c.Union):
    _fields_ = [("flag", c.c_int), ("seconds", c.c_double), ("text", c.c_char_p), ("items", c.POINTER(NodeList))]


Node._fields_ = [("value", Value), ("kind", c.c_int)]


def fields(node):
    if node.kind != 8 or not node.value.items:
        return {}
    items = node.value.items.contents
    if not 0 <= items.count <= 64:
        raise ValueError("unexpected synthetic node map")
    return {items.keys[i]: items.values[i] for i in range(items.count)}


def mixed_cache(handle, get, release, maxima):
    node = Node()
    if get(handle, b"demuxer-cache-state", 6, c.byref(node)) < 0:
        return False
    try:
        values = fields(node)
        streams = values.get(b"ts-per-stream")
        if streams is not None and streams.kind == 7 and streams.value.items:
            items = streams.value.items.contents
            if not 0 <= items.count <= 3:
                raise ValueError("unexpected synthetic stream type count")
            for i in range(items.count):
                track = fields(items.values[i])
                kind = track.get(b"type")
                if kind is None or kind.kind != 1 or kind.value.text not in (b"audio", b"video"):
                    continue
                peaks = maxima[kind.value.text.decode()]
                for key in ("reader-pts", "cache-end"):
                    item = track.get(key.encode())
                    if item is not None and item.kind == 5:
                        v = item.value.seconds
                        peaks[key] = max(v, peaks.get(key, v))
        eof = values.get(b"eof")
        return eof is not None and eof.kind == 3 and eof.value.flag == 1
    finally:
        release(c.byref(node))


def probe(path, port, mixed=False):
    if not path.is_absolute() or path.name.lower() != "libmpv-2.dll" or not 0 < port < 65536:
        raise ValueError("invalid fixture inputs")
    with path.open("rb") as archive:
        if hashlib.file_digest(archive, "sha256").hexdigest() != "94fb87247732c59915cd59808bc582e843a71c22214b7b6c1e5563aa8149cef4":
            raise ValueError("unexpected DLL hash")
        dll = c.CDLL(str(path), winmode=0x900)
    def bind(name, result, *args):
        f = getattr(dll, "mpv_" + name)
        f.restype, f.argtypes = result, args
        return f
    ptr, string, flag, real = c.c_void_p, c.c_char_p, c.c_int, c.c_double
    create = bind("create", ptr)
    destroy = bind("terminate_destroy", None, ptr)
    init = bind("initialize", flag, ptr)
    option = bind("set_option_string", flag, ptr, string, string)
    get = bind("get_property", flag, ptr, string, flag, ptr)
    command = bind("command", flag, ptr, c.POINTER(string))
    event = bind("wait_event", c.POINTER(Event), ptr, real)
    free_node = bind("free_node_contents", None, c.POINTER(Node))
    free = bind("free", None, ptr)
    if bind("client_api_version", c.c_ulong)() != 0x20006:
        raise ValueError("unexpected client ABI")
    h = create()
    if not h:
        raise RuntimeError("create failed")
    def prop(name, kind, dtype):
        v = dtype()
        return v.value if get(h, name.encode(), kind, c.byref(v)) == 0 else None
    def text_equals(name, expected):
        value = string()
        if get(h, name, 1, c.byref(value)) < 0:
            return None
        try:
            return value.value == expected
        finally:
            free(c.cast(value, ptr))

    try:
        for name, value in {"config":"no", "load-scripts":"no", "ytdl":"no", "terminal":"no",
                            "ao":"null", "vo":"null", "hwdec":"no", "speed":"1", "keep-open":"yes"}.items():
            if option(h, name.encode(), value.encode()) < 0:
                raise RuntimeError("fixture option failed")
        url = f"http://127.0.0.1:{port}/master.m3u8".encode()
        if init(h) < 0 or command(h, (string*3)(b"loadfile", url, None)) < 0:
            raise RuntimeError("fixture open failed")
        end_reason = end_error = None
        audio_min = audio_max = None
        last_audio = position_with_audio = None
        first_restart = None
        first_pos = last_pos = max_pos = None
        backward = 0
        start_offset = None
        audio_samples = 0
        started = time.monotonic()
        deadline = started + 22
        next_cache = started
        maxima = {"audio": {}, "video": {}}
        first_reader_eof = None
        first_audio_absent_pos = None
        audio_returned = False
        lavf_hls = None
        ffmpeg_pinned = text_equals(b"ffmpeg-version", b"git-2026-11-04-baa68e6") if mixed else None
        while time.monotonic() < deadline:
            ev = event(h, 0.02).contents
            if ev.event_id == 21 and first_restart is None:  # MPV_EVENT_PLAYBACK_RESTART
                first_restart = time.monotonic()
            if ev.event_id == 7 and ev.data:
                end = c.cast(ev.data, c.POINTER(EndFile)).contents
                end_reason, end_error = end.reason, end.error
            pos = prop("time-pos", 5, real)
            if pos is not None:
                if first_pos is None:
                    first_pos = pos
                if last_pos is not None and last_pos - pos > 0.25:
                    backward += 1
                max_pos = max(pos, max_pos) if max_pos is not None else pos
                last_pos = pos
            if start_offset is None:
                start_offset = prop("demuxer-start-time", 5, real)
            audio = prop("audio-pts", 5, real)
            if audio is not None:
                if first_audio_absent_pos is not None:
                    audio_returned = True
                audio_samples += 1
                last_audio = audio
                position_with_audio = prop("time-pos", 5, real)
                audio_min = min(audio_min, audio) if audio_min is not None else audio
                audio_max = max(audio_max, audio) if audio_max is not None else audio
            elif mixed and last_audio is not None and first_audio_absent_pos is None and pos is not None:
                first_audio_absent_pos = pos
            now = time.monotonic()
            if mixed and lavf_hls is None and first_restart is not None:
                lavf_hls = text_equals(b"current-demuxer", b"lavf") and text_equals(b"file-format", b"hls")
            if mixed and now >= next_cache:
                if mixed_cache(h, get, free_node, maxima) and first_reader_eof is None:
                    first_reader_eof = now - started
                next_cache = now + .1
            eof = prop("eof-reached", 3, flag)
            if eof == 1 or end_reason is not None:
                extra = (dict(reader_eof_wall=first_reader_eof, terminal_wall=time.monotonic()-started,
                              cache_max=maxima, ffmpeg_pinned=ffmpeg_pinned, lavf_hls=lavf_hls,
                              first_audio_absent_pos=first_audio_absent_pos, audio_returned=audio_returned) if mixed else {})
                return dict(**extra, eof=eof, end_reason=end_reason, end_error=end_error,
                            restart_to_eof_s=None if first_restart is None else time.monotonic()-first_restart,
                            demux_start=start_offset, first_pos=first_pos, max_pos=max_pos, position_rewinds=backward,
                            position=prop("time-pos", 5, real), duration=prop("duration", 5, real),
                            audio_min=audio_min, audio_max=audio_max, audio_samples=audio_samples,
                            last_audio=last_audio, position_with_audio=position_with_audio)
        raise RuntimeError("no EOF observation within deadline")
    finally:
        destroy(h)


if __name__ == "__main__":
    if len(sys.argv) not in (3, 4) or (len(sys.argv) == 4 and sys.argv[3] != "mixed"):
        raise SystemExit(2)
    print(json.dumps(probe(Path(sys.argv[1]), int(sys.argv[2]), len(sys.argv) == 4), allow_nan=False))
