"""Read presentation timestamps and the independent strips from synthetic HLS."""

from fractions import Fraction
import json
import subprocess


def require(condition, reason):
    if not condition:
        raise ValueError(reason)


def luminance(frame, row, col):
    i = (row * 960 + col * 60 + 30) * 4
    value = sum(frame[i:i + 3]) // 3
    require(value <= 63 or value >= 192, "fixture marker ambiguous")
    return int(value >= 192)


def read_markers(playlist, frame_count):
    command = ["ffmpeg", "-nostdin", "-v", "error", "-threads", "2", "-i", str(playlist),
               "-filter_complex_threads", "1", "-filter_complex",
               "[0:v]format=bgra,split[a][b];[a]crop=960:1:240:972[x];[b]crop=960:1:240:1039[y];[x][y]vstack[out]",
               "-map", "[out]", "-an", "-fps_mode", "passthrough", "-threads", "1", "-f", "rawvideo", "pipe:1"]
    data = subprocess.run(command, check=True, capture_output=True).stdout
    size = 960 * 2 * 4
    require(len(data) == frame_count * size, "reference has wrong decoded frame count")
    markers = []
    for offset in range(0, len(data), size):
        frame = memoryview(data)[offset:offset + size]
        a = [luminance(frame, 0, i) for i in range(16)]
        b = [luminance(frame, 1, i) for i in range(16)]
        require(a[0] == b[0] == a[15] == b[15] == 1 and a[1] == b[1] == 0 and
                all(a[i] != b[i] for i in range(2, 15)), "reference frame marker unreadable")
        markers.append(sum(a[i] << (i - 2) for i in range(2, 15)))
    return markers


def presentation_timestamps(playlist, fps, duration):
    command = ["ffprobe", "-v", "error", "-select_streams", "v:0", "-show_streams", "-show_frames",
               "-show_entries", "stream=width,height,time_base:frame=best_effort_timestamp",
               "-of", "json", str(playlist)]
    decoded = json.loads(subprocess.run(command, check=True, capture_output=True).stdout)
    streams, frames = decoded["streams"], decoded["frames"]
    require(len(streams) == 1 and (streams[0]["width"], streams[0]["height"]) == (1920, 1080) and
            len(frames) == fps * duration, "unexpected reference video format")
    step = Fraction(streams[0]["time_base"])
    timestamps = [frame["best_effort_timestamp"] for frame in frames]
    require(all(type(t) is int for t in timestamps), "reference lacks a frame timestamp")
    offsets = [(t - timestamps[0]) * step for t in timestamps]
    require(all(t == Fraction(i, fps) for i, t in enumerate(offsets)), "reference is not the exact fixture cadence")
    return [t * step for t in timestamps]
