import json
import os
from pathlib import Path
import sys
import tempfile
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "runtime"))
from preflight import phase
from preflight_guard import open_receipt


class ReadinessGate(unittest.TestCase):
    def test_valid_flags_with_sticky_error_do_not_admit_ready(self):
        receipt = dict(Version=4, Armed=True, ArmGeneration=1, ArmValid=True, Ready=True)
        ready = "READY_CLOSE_NORMALLY_NOW"
        self.assertEqual(phase(receipt)[0], ready)
        receipt.update(WriteError=True, WriteErrorStage="replace", WriteErrorCode=32)
        self.assertNotEqual(phase(receipt)[0], ready)


@unittest.skipUnless(os.name == "nt", "requires Windows file sharing")
class ReadinessReplacement(unittest.TestCase):
    def test_actual_preflight_reader_permits_rename_while_open(self):
        with tempfile.TemporaryDirectory() as temp:
            receipt = Path(temp) / "readiness.json"
            moved = receipt.with_suffix(".previous")
            receipt.write_text('{"Version":4,"StableMedia":0}', encoding="utf-8")
            with open_receipt(receipt) as old:
                os.rename(receipt, moved)
                self.assertEqual(json.load(old)["StableMedia"], 0)
            receipt.write_text('{"Version":4,"StableMedia":123}', encoding="utf-8")
            with open_receipt(receipt) as current:
                self.assertEqual(json.load(current)["StableMedia"], 123)
