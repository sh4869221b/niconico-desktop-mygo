"""Check stock FFmpeg and FFprobe CMAF suffix handling on local synthetic HLS."""

import argparse
from contextlib import contextmanager
from functools import partial
import hashlib
from http.server import SimpleHTTPRequestHandler, ThreadingHTTPServer
import json
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import threading


HLS = [
    "-max_alloc", "100663296",
    "-protocol_whitelist", "http,tcp,crypto",
    "-format_whitelist", "hls,mov,mpegts,aac",
    "-rw_timeout", "10000000", "-f", "hls",
]


class FixtureHandler(SimpleHTTPRequestHandler):
    def log_message(self, *args):
        pass


@contextmanager
def serve(directory):
    with ThreadingHTTPServer(("127.0.0.1", 0), partial(FixtureHandler, directory=directory)) as server:
        worker = threading.Thread(target=server.serve_forever, daemon=True)
        worker.start()
        try:
            yield f"http://127.0.0.1:{server.server_port}"
        finally:
            server.shutdown()
            worker.join()


def run(*args, cwd=None):
    return subprocess.run(args, capture_output=True, timeout=30, check=False, cwd=cwd)


def checked(*args, cwd=None):
    result = run(*args, cwd=cwd)
    if result.returncode:
        raise ValueError(f"tool command failed with status {result.returncode}")
    return result.stdout


def tool_info(tool, name):
    version = checked(tool, "-version").splitlines()[0].decode("ascii").split()[2]
    settings = checked(tool, "-hide_banner", "-h", "demuxer=hls").decode("ascii")
    picky = next((line for line in settings.splitlines() if "-extension_picky" in line), "")
    if not re.search(r"\(default (?:true|1)\)", picky):
        raise ValueError(f"{name} does not advertise default extension checking")
    print(json.dumps({"tool": name, "version": version, "extension_check_default": True}))
    return version


def generate(encoder, directory, video):
    directory.mkdir()
    args = [encoder, "-v", "error", "-nostdin"]
    if video:
        args += ["-f", "lavfi", "-i", "testsrc2=s=96x64:r=30:d=2"]
    args += ["-f", "lavfi", "-i", "sine=f=880:r=48000:d=2"]
    if video:
        args += ["-c:v", "libx264", "-threads:v", "1", "-g", "30", "-sc_threshold", "0"]
    args += ["-c:a", "aac", "-f", "hls", "-hls_segment_type", "fmp4",
             "-hls_fmp4_init_filename", "init.mp4", "-hls_segment_filename", "fragment%03d.m4s",
             "-hls_playlist_type", "vod", "-hls_time", "1", "index.m3u8"]
    checked(*args, cwd=directory)


def change_suffix(source, target, suffix):
    target.mkdir()
    manifest = (source / "index.m3u8").read_text(encoding="utf-8")
    shutil.copyfile(source / "init.mp4", target / "init.mp4")
    original = hashlib.sha256()
    renamed = hashlib.sha256()
    for name in re.findall(r"(?m)^([A-Za-z0-9_-]+)\.m4s$", manifest):
        data = (source / f"{name}.m4s").read_bytes()
        original.update(data)
        dest = target / f"{name}.{suffix}"
        dest.write_bytes(data)
        renamed.update(dest.read_bytes())
    if original.digest() != renamed.digest() or original.digest() == hashlib.sha256().digest():
        raise ValueError("compressed fragment mismatch")
    (target / "index.m3u8").write_text(re.sub(r"(?m)\.m4s$", "." + suffix, manifest), encoding="utf-8")
    return original.hexdigest()


def result_status(result):
    if not result.returncode:
        return "success"
    if b"mismatches allowed extensions" in result.stderr.lower():
        return "segment-extension-mismatch"
    return "other-failure"


def test_pair(base, video, suffix, ffmpeg, ffprobe, reproduce_old):
    expected = ["aac", "h264"] if video else ["aac"]
    media = "muxed" if video else "audio"
    signatures = []
    for ext in ("m4s", suffix):
        playlist = f"{base}/{media}-{ext}/index.m3u8"
        probe = run(ffprobe, "-v", "error", *HLS, "-show_entries", "stream=codec_name",
                    "-of", "json", playlist)
        flags = [ffmpeg, "-v", "error", "-nostdin", "-xerror", *HLS, "-i", playlist]
        if video:
            flags += ["-map", "0:v:0", "-c:v", "rawvideo", "-threads:v", "1", "-pix_fmt", "nv12"]
        flags += ["-map", "0:a:0", "-c:a", "pcm_s16le", "-ac", "2", "-ar", "48000", "-t", "0.4"]
        # The minimal Linux reference build lacks the framehash muxer.
        decode = run(*flags, "-f", "null" if reproduce_old else "framehash", "-")
        outcomes = [result_status(probe), result_status(decode)]
        print(json.dumps({"media": media, "suffix": ext, "protocol": "loopback-http",
                          "ffprobe": outcomes[0], "ffmpeg": outcomes[1]}))
        if reproduce_old and ext != "m4s":
            if outcomes != ["segment-extension-mismatch"] * 2:
                raise ValueError("expected the legacy extension mismatch in both tools")
            continue
        if outcomes != ["success"] * 2:
            raise ValueError("the pinned pair cannot open this fixture")
        streams = sorted(item["codec_name"] for item in json.loads(probe.stdout)["streams"])
        if streams != expected:
            raise ValueError("unexpected stock FFprobe stream layout")
        if not reproduce_old:
            types = set(re.findall(rb"(?m)^#media_type\s+\d+:\s+(\w+)", decode.stdout))
            wanted = {b"audio", b"video"} if video else {b"audio"}
            packet_tracks = {int(row.split(b",", 1)[0]) for row in decode.stdout.splitlines()
                             if row and not row.startswith(b"#")}
            if types != wanted or len(packet_tracks) != len(wanted):
                raise ValueError("decoder did not produce packets for each selected stream")
            signatures.append(hashlib.sha256(decode.stdout).hexdigest())
    if signatures:
        if len(set(signatures)) != 1:
            raise ValueError("decoded output changed with the suffix")
        print(json.dumps({"media": media, "decoded_framehash_sha256": signatures[0], "suffixes_equal": True}))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--ffmpeg", required=True)
    parser.add_argument("--ffprobe", required=True)
    parser.add_argument("--encoder", help="optional fixture generator when testing a minimal legacy build")
    parser.add_argument("--expect-version-prefix")
    parser.add_argument("--reproduce-old", action="store_true")
    args = parser.parse_args()
    versions = [tool_info(args.ffmpeg, "ffmpeg"), tool_info(args.ffprobe, "ffprobe")]
    if versions[0] != versions[1] or (args.expect_version_prefix and
                                    not versions[0].startswith(args.expect_version_prefix)):
        raise ValueError("unexpected executable versions or mixed executable pair")
    with tempfile.TemporaryDirectory(prefix="mygo-cmaf-compat-") as directory:
        root = Path(directory)
        for name, video, suffix in (("muxed", True, "cmfv"), ("audio", False, "cmfa")):
            base, alias = root / f"{name}-m4s", root / f"{name}-{suffix}"
            generate(args.encoder or args.ffmpeg, base, video)
            digest = change_suffix(base, alias, suffix)
            print(json.dumps({"media": name, "identical_compressed_fragments_sha256": digest}))
        with serve(root) as base:
            test_pair(base, True, "cmfv", args.ffmpeg, args.ffprobe, args.reproduce_old)
            test_pair(base, False, "cmfa", args.ffmpeg, args.ffprobe, args.reproduce_old)


if __name__ == "__main__":
    main()
