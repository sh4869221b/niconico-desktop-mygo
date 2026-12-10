"""Package only the audited diagnostic exe, instructions and notices."""
from pathlib import Path
import hashlib
import json
import struct
import subprocess
import sys
import zipfile


def sha(data):
    return hashlib.sha256(data).hexdigest()


def main(exe, output):
    repo = Path(__file__).resolve().parents[2]
    version = repo / "verification/gstreamer-backend"
    data = exe.read_bytes()
    pe = struct.unpack_from("<I", data, 0x3C)[0]
    if data[:2] != b"MZ" or data[pe:pe+6] != b"PE\0\0\x64\x86":
        raise ValueError("expected only a Windows x64 executable")
    commit = subprocess.check_output(
        ["git", "rev-parse", "HEAD"], cwd=repo, text=True
    ).strip()
    tree = subprocess.check_output(
        ["git", "rev-parse", "HEAD^{tree}"], cwd=repo, text=True
    ).strip()
    files = {"MyGo-GStreamer-D3D11.test.exe": data}
    for name in ("D3D11-SMOKE.md", "prepare-windows-runtime.ps1", "stage-runtime.py", "windows-wheels.txt"):
        files[name] = (version / name).read_bytes()
    for name in (
        "go-LICENSE", "go-text-typesetting-LICENSE", "golang-x-image-LICENSE",
        "golang-x-net-LICENSE", "golang-x-text-LICENSE", "mygo-LICENSE", "purego-LICENSE",
    ):
        files["licenses/" + name] = (repo / "third_party" / name).read_bytes()
    manifest = {
        "source": commit,
        "tree": tree,
        "target": "windows/amd64",
        "build": "CGO_ENABLED=0 go test -mod=readonly -tags mygo_gstreamer_probe -trimpath -buildvcs=false -c",
        "runtime": "external GStreamer 1.28.9 and FFmpeg 8.0.1",
        "sha256": {name: sha(content) for name, content in sorted(files.items())},
    }
    files["MANIFEST.json"] = (json.dumps(manifest, indent=2) + "\n").encode()
    with zipfile.ZipFile(output, "x") as dest:
        for name, content in sorted(files.items()):
            # Use the same timestamps, modes and uncompressed bytes on both
            # runner and local rebuild so the ZIP hash is reproducible.
            entry = zipfile.ZipInfo(name, date_time=(1980, 1, 1, 0, 0, 0))
            entry.create_system = 3
            entry.external_attr = 0o100644 << 16
            dest.writestr(entry, content)
    with zipfile.ZipFile(output) as archive:
        if archive.testzip() is not None or set(archive.namelist()) != set(files):
            raise ValueError("kit verification failed")
        if any(sha(archive.read(name)) != digest for name, digest in manifest["sha256"].items()):
            raise ValueError("kit member hash mismatch")
    print(f"source={commit} tree={tree}")
    print(f"EXE SHA-256 {sha(data)}")
    print(f"ZIP SHA-256 {sha(output.read_bytes())}")


if __name__ == "__main__":
    main(Path(sys.argv[1]), Path(sys.argv[2]))
