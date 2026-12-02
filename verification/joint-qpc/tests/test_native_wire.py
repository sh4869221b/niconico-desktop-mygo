import json
import os
from pathlib import Path
import sys
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "runtime"))
from bridge_tools import verify_mode

META = {"clock_mode": "qpc-native", "joint_series": "on"}


@unittest.skipUnless(os.environ.get("MYGO_TEST_NATIVE_WIRE_PATH"), "requires the Go fixture")
class NativeWire(unittest.TestCase):
    def read_fixture(self):
        path = Path(os.environ["MYGO_TEST_NATIVE_WIRE_PATH"])
        return json.loads(path.read_text(encoding="utf-8"))

    def test_accepts_go_json_string_zero(self):
        capture = self.read_fixture()
        rows = capture["Acquisition"]["Rows"]
        self.assertEqual(len(rows), 650)
        for row in rows:
            self.assertEqual(row["GoEnterBeforeQPC"], "0")
            self.assertEqual(row["GoReturnAfterQPC"], "0")
            self.assertIs(row["GoEnterOK"], False)
            self.assertIs(row["GoReturnOK"], False)
        self.assertEqual(verify_mode(capture, META), "qpc-native")
        self.assertEqual(capture["Joint"]["Windows"], [])

    def test_unused_cross_clock_fields_require_canonical_zero_or_false(self):
        capture = self.read_fixture()
        row = capture["Acquisition"]["Rows"][325]
        bracket = capture["Acquisition"]["Bridge"]["EndRead"]
        for obj, field, values in (
            (row, "GoEnterBeforeQPC", ["1", 1, False, None, 0.0, "", "00", "０", "-0"]),
            (row, "GoReturnAfterQPC", ["1", True, None]),
            (row, "GoEnterOK", ["false", 0, None, True]),
            (row, "GoReturnOK", [0, None, True]),
            (bracket, "QPCBefore", ["1", False, None, 0.0, "00"]),
            (bracket, "OK", [0, None, True]),
        ):
            original = obj[field]
            for value in values:
                with self.subTest(field=field, value=value):
                    obj[field] = value
                    with self.assertRaisesRegex(ValueError, "invalid or nonzero"):
                        verify_mode(capture, META)
            del obj[field]
            with self.subTest(missing=field):
                with self.assertRaisesRegex(ValueError, "invalid or nonzero"):
                    verify_mode(capture, META)
            obj[field] = original

    def test_go_fixture_still_rejects_missing_attempt_frequency_and_unresolved(self):
        for fault, message in (
            ("attempt", "attempt coverage"),
            ("frequency", "frequency mismatch"),
            ("dxgi", "DXGI frequency mismatch"),
            ("unresolved", "Unresolved"),
        ):
            with self.subTest(fault=fault):
                capture = self.read_fixture()
                if fault == "attempt":
                    capture["Acquisition"]["Rows"].pop(325)
                elif fault == "frequency":
                    capture["Acquisition"]["Bridge"]["EndFrequency"] = "10000001"
                elif fault == "dxgi":
                    capture["Rows"][0]["Stats"]["Hz"] += 1
                else:
                    capture["Joint"]["Unresolved"][0] = 1
                with self.assertRaisesRegex(ValueError, message):
                    verify_mode(capture, META)
