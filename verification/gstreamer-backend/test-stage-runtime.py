from pathlib import Path
import runpy
import struct
import tempfile
import unittest


stage = runpy.run_path(str(Path(__file__).with_name("stage-runtime.py")))["main"]


class RuntimeLayoutTest(unittest.TestCase):
    def test_nested_wheel_scheme_stages_libraries_and_rejects_ambiguity(self):
        with tempfile.TemporaryDirectory() as name:
            base = Path(name)
            wheels = base / "unpacked"
            modules = (
                "gstreamer_libs", "gstreamer_ext_runtime", "gstreamer_plugins_libs",
                "gstreamer_plugins", "gstreamer_plugins_restricted", "gstreamer_plugins_gpl_restricted",
            )
            library_root = wheels / "gstreamer_libs-1.28.9.data" / "platlib" / modules[0]
            (library_root / "bin").mkdir(parents=True)
            for module in modules[1:]:
                (wheels / module).mkdir()
            fake_dll = bytearray(70)
            fake_dll[:2] = b"MZ"
            struct.pack_into("<I", fake_dll, 0x3C, 64)
            fake_dll[64:] = b"PE\0\0\x64\x86"
            for lib in (
                "gstreamer-1.0-0.dll", "gstapp-1.0-0.dll", "gstvideo-1.0-0.dll",
                "gobject-2.0-0.dll", "glib-2.0-0.dll",
            ):
                (library_root / "bin" / lib).write_bytes(fake_dll)
            stage(wheels, base / "staged")
            self.assertEqual((base / "staged/bin/gstreamer-1.0-0.dll").read_bytes(), fake_dll)
            (wheels / modules[0]).mkdir()
            with self.assertRaisesRegex(ValueError, "found 2"):
                stage(wheels, base / "ambiguous")


if __name__ == "__main__":
    unittest.main()
