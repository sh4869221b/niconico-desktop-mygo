"""Stage only native DLLs from the hash-checked Cerbero wheels."""
from pathlib import Path
import hashlib
import shutil
import struct
import sys


def pe_x64(path):
    with path.open("rb") as f:
        if f.read(2) != b"MZ":
            return False
        f.seek(0x3c)
        data = f.read(4)
        if len(data) != 4:
            return False
        f.seek(struct.unpack("<I", data)[0])
        return f.read(6) == b"PE\0\0\x64\x86"


def checksum(path):
    with path.open("rb") as f:
        return hashlib.file_digest(f, "sha256").digest()


def main(site, root):
    if root.exists():
        raise ValueError("runtime target must be fresh")
    modules = (
        "gstreamer_libs", "gstreamer_ext_runtime", "gstreamer_plugins_libs",
        "gstreamer_plugins", "gstreamer_plugins_restricted", "gstreamer_plugins_gpl_restricted",
    )
    for module in modules:
        # An uninstalled wheel can place its module under a .data install
        # scheme. Locate the exact DLL payload directory without moving
        # or importing any Python package.
        candidates = [path for path in site.rglob(module) if path.is_dir()]
        if len(candidates) != 1:
            raise ValueError(f"expected one verified module payload for {module}; found {len(candidates)}")
        source = candidates[0]
        for sub in ("bin", "lib/gstreamer-1.0"):
            dst = root / sub
            dst.mkdir(parents=True, exist_ok=True)
            for dll in sorted((source / sub).glob("*.dll")):
                if not pe_x64(dll):
                    raise ValueError(f"not x64 PE: {module}/{sub}/{dll.name}")
                dest = dst / dll.name
                if not dest.exists():
                    shutil.copyfile(dll, dest)
                elif checksum(dll) != checksum(dest):
                    raise ValueError(f"conflicting wheel payload for {dll.name}")
    for library in (
        "gstreamer-1.0-0.dll", "gstapp-1.0-0.dll", "gstvideo-1.0-0.dll",
        "gobject-2.0-0.dll", "glib-2.0-0.dll",
    ):
        if not (root / "bin" / library).is_file():
            raise ValueError(f"required GStreamer library missing: {library}")
    plugins = root / "lib/gstreamer-1.0"
    for hint in ("adaptivedemux2", "d3d11", "mediafoundation", "libav", "openh264", "faad"):
        matching = [p.name for p in plugins.glob(f"*{hint}*.dll")]
        print(f"package-{hint}: {','.join(matching) or 'absent'}")


if __name__ == "__main__":
    main(Path(sys.argv[1]), Path(sys.argv[2]))
