import json
from pathlib import Path
from tempfile import TemporaryDirectory
import unittest

from mf_compare_kit import EXE, TRIALS, aggregate, seal, verify


class MFCompareKitTest(unittest.TestCase):
    def test_checksum_rejects_modified_media(self):
        with TemporaryDirectory() as temp:
            kit = Path(temp)
            (kit / EXE).write_bytes(b'synthetic test binary placeholder')
            for variant in ('normal', 'audio-plus-250ms'):
                folder = kit / 'media' / variant
                folder.mkdir(parents=True)
                (folder / 'index.m3u8').write_text('#EXTM3U\n', encoding='ascii')
            (kit / 'media' / 'fixture.json').write_text('{}', encoding='ascii')
            seal(kit)
            self.assertEqual(len(verify(kit)), 64)
            (folder / 'seg000.ts').write_bytes(b'unexpected segment')
            with self.assertRaisesRegex(ValueError, 'differ'):
                verify(kit)

    def test_extracts_only_named_aggregate(self):
        data = {'startup': {'1': {'tick': {'0': 1}}}}
        output = f'unrelated diagnostic\n    frame_server_measure_windows_test.go:286: frame-server summary {json.dumps(data)}\n'
        self.assertEqual(aggregate(output, 'frame-server summary'), data)
        self.assertEqual(aggregate(output, 'mf-gpu summary'), {})

    def test_matrix_keeps_all_controls(self):
        self.assertEqual(len(set(TRIALS)), 8)
        for variant, mode, probe in TRIALS:
            self.assertIn((variant, mode, not probe), TRIALS)


if __name__ == '__main__':
    unittest.main()
