from fractions import Fraction
import unittest

from attribute_mf import ID_COUNT, REFERENCE, review
from test_analyze_output import IDS, RECEIPT, make_trace


REFERENCE_DATA = {"schema": REFERENCE, "fixture_receipt_sha256": RECEIPT, "validated_marker_count": ID_COUNT,
                  "relative_pts_100ns": [round(Fraction(i * 10_000_000, 60)) for i in range(ID_COUNT)]}


def trace_with_stages(mixed=False):
    trace = make_trace()
    ticks, draws, gen = [], [], 0
    for i in range(460, 1100):
        q = i * 10_000_000 // 60
        poll = {"seq": len(ticks)+1, "tick_return_qpc": q + 30, "tick_hresult": 0,
                "pts_100ns": 14_500_000 + REFERENCE_DATA["relative_pts_100ns"][i]}
        ticks.append(poll)
        if mixed and i == 500:
            poll.update(tick_hresult=1, pts_100ns=0)
            continue
        if mixed and i == 501:
            poll.update(transfer="copy-unconfirmed", transfer_return_qpc=q+60, copy_hresult=0x80004005)
            continue
        gen += 1
        poll.update(transfer="copied", transfer_return_qpc=q+60, generation=gen)
        if mixed and i == 502:
            continue
        poll["selected_qpc"] = q + 120
        if mixed and i == 503:
            continue
        poll["renderer_ref_qpc"] = q + 180
        if mixed and i == 506:
            continue
        row = {"seq": len(draws)+1, "video_ref": len(draws)+1, "draw_qpc": q + 200,
               "present_enter_qpc": q + 300, "present_return_qpc": q + 400, "attempts": 1, "hresult": 0,
               "marker_source_pts_ns": i * 10**9 // 60, "marker": i, "mf_generation": gen,
               "marker_read": "decoded", "marker_read_qpc": q + 500}
        if mixed and i == 504:
            row.update(attempts=0, present_enter_qpc=0, present_return_qpc=0)
        if mixed and i == 505:
            del row["marker"], row["marker_source_pts_ns"]
            row["marker_read"] = "unreadable"
            trace["failure"] = "marker-unreadable"
        draws.append(row)
    trace["mf_stages"] = {"closed_qpc": ticks[-1]["tick_return_qpc"] + 10_000, "ticks": ticks}
    trace["rows"] = draws
    return trace


class AttributeMFTests(unittest.TestCase):
    def test_contiguous_fixture_is_also_measured_by_existing_gate(self):
        out = review(trace_with_stages(), REFERENCE_DATA, RECEIPT, IDS)
        self.assertEqual(out["status"], "attributed-at-application-boundaries")
        self.assertEqual(out["counts"], {"observed-at-app-output": 600})
        self.assertEqual(out["app_output_admission"], "measured-app-output")
        self.assertEqual(out["app_output_control"], "matched")

    def test_first_unproven_boundary_for_each_missing_id(self):
        out = review(trace_with_stages(mixed=True), REFERENCE_DATA, RECEIPT, IDS)
        self.assertEqual(out["status"], "attributed-at-application-boundaries")
        self.assertEqual(out["missing_ids_by_first_unproven_boundary"], {
            "not-returned-by-polled-mf-tick": [500],
            "tick-without-proven-transfer": [501],
            "transfer-generation-not-selected": [502],
            "selected-generation-without-recorded-draw": [503],
            "draw-without-s-ok-present": [504],
            "s-ok-submission-without-readable-marker": [505],
            "renderer-referenced-without-recorded-draw": [506],
        })
        self.assertEqual(out["counts"]["observed-at-app-output"], 593)
        self.assertEqual(out["app_output_admission"], "unknown")
        self.assertEqual(out["bracket_tick_s_false"], 1)

    def test_unstable_pts_or_provenance_fails_closed(self):
        corruptions = [
            lambda t: t["mf_stages"]["ticks"][70].update(pts_100ns=23),
            lambda t: t["mf_stages"]["ticks"][70].update(generation=1),
            lambda t: t["mf_stages"]["ticks"][70].update(tick_hresult=0x80004005, pts_100ns=0),
            lambda t: t["mf_stages"].update(closed_qpc=0),
            lambda t: t["mf_stages"].update(failure="mf-renderer-fallback"),
            lambda t: t["rows"][10].update(mf_generation=5),
            lambda t: t["rows"][70].update(marker_read_qpc=0),
            lambda t: t["rows"][70].update(attempts=2),
            lambda t: t["rows"][70].update(video_ref=3),
            lambda t: t["rows"][70].update(marker=1, marker_source_pts_ns=10**9 // 60),
            lambda t: t["rows"].__setitem__(70, []),
        ]
        for corrupt in corruptions:
            trace = trace_with_stages()
            corrupt(trace)
            out = review(trace, REFERENCE_DATA, RECEIPT, IDS)
            self.assertEqual(out["status"], "unknown")
            self.assertNotIn("counts", out)

    def test_needs_same_fixture_and_anchors_on_both_sides(self):
        reference = {**REFERENCE_DATA, "fixture_receipt_sha256": "c"*64}
        self.assertEqual(review(trace_with_stages(), reference, RECEIPT, IDS)["status"], "unknown")
        trace = trace_with_stages()
        trace["rows"] = trace["rows"][:-20]
        self.assertEqual(review(trace, REFERENCE_DATA, RECEIPT, IDS)["status"], "unknown")


if __name__ == "__main__":
    unittest.main()
