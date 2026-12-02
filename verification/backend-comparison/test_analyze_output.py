from pathlib import Path
import unittest

from analyze_output import SCHEMA, assess, compare
from verify_pair import read_json


MANIFEST = read_json(Path(__file__).with_name("pair.json"))
RECEIPT = "a" * 64
IDS = (480, 1079)


def motion(lane):
    state = {"mygo_reduce_motion": True, "danmaku_shown": True, "danmaku_policy": "show"}
    return {"schema": "mygo-fixture-danmaku-v1", "backend": lane, "windows_animations_at_start": False,
            "windows_animations_at_finish": False, "fixture_override_applied": True,
            "display_state_changed": False, "first": state, "last": state}


def make_trace(hold=False, lane="mf", duplicate=False):
    rows = []

    def append(qpc, ref, marker=None):
        seq = len(rows) + 1
        row = {"seq": seq, "video_ref": seq if ref < 0 else ref, "draw_qpc": qpc,
               "present_enter_qpc": qpc + 30, "present_return_qpc": qpc + 100,
               "attempts": 1, "hresult": 0}
        if marker is not None:
            row["marker"] = marker
            row["marker_source_pts_ns"] = marker * 10**9 // 60
        rows.append(row)

    for i in range(479, 1081):
        qpc = i * 10_000_000 // 60
        marker = 599 if hold and 600 <= i <= 611 else i
        if duplicate and i == 760:
            append(qpc - 900, -1, i - 1)
        append(qpc, -1, marker)
        if i == 520:
            append(qpc + 200, len(rows))
            append(qpc + 400, 0)
    return {"schema": SCHEMA, "backend": lane, "fixture_receipt_sha256": RECEIPT,
            "exe_sha256": "b" * 64, "draw_size_px": [1084, 721], "video_rect_px": [0, 50, 900, 500],
            "renderer_bound": True, "renderer_closed": True, "qpc_hz": 10_000_000, "end_qpc_hz": 10_000_000,
            "qpc_pair_ticks_median": 1, "readback_probe_ticks": 10_000, "readback_probes": 1204, "rows": rows}


class OutputComparisonTests(unittest.TestCase):
    def test_normal_distinguishes_redraw_and_ui_only_without_overdetecting(self):
        review = assess(make_trace(), RECEIPT, IDS, False)
        self.assertEqual(review["control"], "matched")
        self.assertEqual(review["gaps"], [])
        self.assertEqual(review["new_video_submissions"], 600)
        self.assertEqual(review["same_image_redraws"], 1)
        self.assertEqual(review["no_video_batch_submissions"], 1)
        self.assertAlmostEqual(review["present_return_interval_p95_ms"], 1000 / 60, places=3)

    def test_200_ms_freeze_with_known_resume(self):
        review = assess(make_trace(True), RECEIPT, IDS, True)
        self.assertEqual(review["control"], "matched")
        self.assertEqual(review["new_video_submissions"], 588)
        self.assertEqual(review["new_images_with_expected_repeated_marker"], 12)
        gap, = review["gaps"]
        self.assertEqual((gap["from"], gap["to"]), (599, 612))
        self.assertAlmostEqual(review["hold_excess_ms"], 200, places=3)

    def test_unexpected_new_image_duplicate_is_unknown(self):
        review = assess(make_trace(duplicate=True), RECEIPT, IDS, False)
        self.assertEqual(review, {"status": "unknown", "reason": "new image repeated a content marker"})

    def test_provenance_and_present_corruption_are_unknown(self):
        for field, value in (("marker", None), ("marker_source_pts_ns", 0), ("hresult", 1),
                             ("attempts", 2), ("video_ref", 1), ("seq", 2000), ("draw_qpc", 0)):
            with self.subTest(field=field):
                trace = make_trace()
                trace["rows"][15][field] = value
                self.assertEqual(assess(trace, RECEIPT, IDS, False)["status"], "unknown")

    def test_pair_requires_same_exe_video_quad_and_motion(self):
        traces = [make_trace(), make_trace(lane="libmpv-d3d11")]
        states = [motion("mf"), motion("libmpv-d3d11")]
        self.assertEqual(compare(traces, RECEIPT, IDS, False, states, MANIFEST)["status"], "measured-app-output-pair")
        self.assertEqual(compare(traces, RECEIPT, IDS, False, [], MANIFEST)["status"], "unknown")
        traces[1]["video_rect_px"][0] = 1
        self.assertEqual(compare(traces, RECEIPT, IDS, False, states, MANIFEST)["status"], "unknown")

    def test_missing_measurement_interval_cannot_look_smooth(self):
        trace = make_trace()
        trace["rows"] = trace["rows"][:30]
        self.assertEqual(assess(trace, RECEIPT, IDS, False)["status"], "unknown")


if __name__ == "__main__":
    unittest.main()
