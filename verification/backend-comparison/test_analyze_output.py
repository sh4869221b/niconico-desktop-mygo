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
    viewport, rect = [1044, 661], [0, 50, 900, 500]
    marker_rows = [[112.5, 50 + 500 * y / 1080, 562.5, 50 + 500 * (y + 1) / 1080] for y in (972, 1039)]
    geometry = {"viewport_px": viewport, "scene_scale": 1.5, "covered_marker_rows": 3,
                "projection": {"video_rect_px": rect, "marker_rows_ltrb_px": marker_rows},
                "quad": {"rect_xywh_px": rect, "uv_ltrb": [0, 0, 1, 1], "clip_mask": False,
                         "clip_xywh_px": [0, 0, *viewport], "transform0": [1, 0, 0, 0],
                         "transform1": [0, 1, 0, 0], "transform2": [0, 0, 0, 0]},
                "marker_scissors_ltrb_px": [[0, 0, *viewport], [0, 0, *viewport]]}
    return {"schema": SCHEMA, "backend": lane, "fixture_receipt_sha256": RECEIPT,
            "exe_sha256": "b" * 64, "draw_size_px": viewport, "video_rect_px": rect,
            "scene_scale": 1.5, "surface_size_px": [1920, 1080], "surface_dxgi_format": 87,
            "marker_rows_ltrb_px": marker_rows, "first_geometry": geometry,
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

    def test_out_of_range_marker_or_incomplete_scissor_cannot_pass(self):
        edits = (
            lambda t: t["marker_rows_ltrb_px"][1].__setitem__(3, 700),
            lambda t: t["first_geometry"]["marker_scissors_ltrb_px"][1].__setitem__(3, 510),
            lambda t: t["first_geometry"].update(covered_marker_rows=1),
            lambda t: t["first_geometry"]["quad"]["uv_ltrb"].__setitem__(3, 0.96),
            lambda t: t["first_geometry"]["quad"].update(clip_mask=True),
            lambda t: t.update(surface_size_px=[1044, 661]),
            lambda t: t.update(scene_scale=float("nan")),
            lambda t: t.update(geometry_failures={"quad-uv-invalid": {"count": 1}}),
        )
        for change in edits:
            trace = make_trace()
            change(trace)
            self.assertEqual(assess(trace, RECEIPT, IDS, False)["status"], "unknown")

    def test_native_failure_reason_survives_missing_rows(self):
        receipt = {"schema": SCHEMA, "backend": "mf", "failure": "marker-outside-uv"}
        review = assess(receipt, RECEIPT, IDS, False)
        self.assertEqual((review["status"], review["native_failure"]), ("unknown", "marker-outside-uv"))


if __name__ == "__main__":
    unittest.main()
