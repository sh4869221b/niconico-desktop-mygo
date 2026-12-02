from fractions import Fraction
import unittest

from attribute_mf import REFERENCE, markers_for_slots, review
from test_analyze_output import RECEIPT, make_trace
from test_metronome30 import IDS30


def fixture_reference(hold):
    markers = markers_for_slots(30, hold)
    return {"schema": REFERENCE, "fixture_receipt_sha256": RECEIPT, "fixture_fps": 30,
            "video_hold": hold, "validated_marker_count": len(markers), "slot_marker_ids": markers,
            "relative_pts_100ns": [round(Fraction(i * 10_000_000, 30)) for i in range(len(markers))]}


def trace30(hold, missing=None, coalesced=(), clock=False):
    reference = fixture_reference(hold)
    trace = make_trace()
    trace["fixture_fps"] = 30
    rows, ticks, samples = [], [], []
    generation = 0
    for slot in range(226, 559):
        qpc = slot * trace["qpc_hz"] // 30
        pts = reference["relative_pts_100ns"][slot]
        omitted = (missing or {}).get(slot)
        empty = slot in coalesced or omitted == "poll"
        tick = {"seq": len(ticks)+1, "tick_return_qpc": qpc+20, "tick_hresult": 1 if empty else 0,
                "pts_100ns": 0 if empty else pts+13_000_000}
        ticks.append(tick)
        samples.append({"seq": tick["seq"], "enter_qpc": qpc+70, "return_qpc": qpc+110,
                        "position_valid": True, "position_100ns": pts+5_000})
        if empty:
            continue
        generation += 1
        tick.update(transfer="copied", transfer_return_qpc=qpc+60, generation=generation, selected_qpc=qpc+130)
        if omitted == "draw":
            continue
        tick["renderer_ref_qpc"] = qpc+160
        marker = reference["slot_marker_ids"][slot]
        rows.append({"seq": len(rows)+1, "video_ref": len(rows)+1, "draw_qpc": qpc+200,
                     "present_enter_qpc": qpc+250, "present_return_qpc": qpc+300, "attempts": 1,
                     "hresult": 0, "marker": marker, "marker_source_pts_ns": marker*10**9//30,
                     "mf_generation": generation, "marker_read": "decoded", "marker_read_qpc": qpc+400})
    trace["rows"] = rows
    trace["mf_stages"] = {"closed_qpc": ticks[-1]["tick_return_qpc"]+10_000, "ticks": ticks}
    if clock:
        trace["mf_stages"]["media_clock"] = {"samples": samples}
    return trace, reference


class MFHoldStageTests(unittest.TestCase):
    def test_normal_and_hold_are_independent_even_with_coalesced_repeats(self):
        normal = review(*trace30(False), RECEIPT, IDS30, 30)
        self.assertEqual(normal["counts"], {"observed-at-app-output": 300})
        self.assertEqual(normal["app_output_control"], "matched")
        self.assertNotIn("intentional_hold", normal)
        observed = review(*trace30(True, coalesced=(301, 302, 305)), RECEIPT, IDS30, 30, True)
        self.assertEqual(observed["app_output_control"], "matched")
        self.assertEqual(observed["counts"], {"observed-at-app-output": 294})
        self.assertEqual(observed["missing_ids_by_first_unproven_boundary"], {})
        hold = observed["intentional_hold"]
        self.assertEqual(hold["programmed_slots_inclusive"], [300, 305])
        self.assertEqual(hold["repeat_slots_returned"], [300, 303, 304])
        self.assertAlmostEqual(hold["marker_boundary"]["present_return_ms"], 7000/30, places=3)
        self.assertEqual(observed["media_clock"], {"status": "disabled"})

    def test_late_missing_slots_keep_hold_readout_and_strict_unknown(self):
        observed = review(*trace30(True, missing={422: "poll", 424: "draw"}, clock=True), RECEIPT, IDS30, 30, True)
        self.assertEqual(observed["status"], "attributed-at-application-boundaries")
        self.assertEqual(observed["app_output_admission"], "unknown")
        self.assertEqual(observed["app_output_control"], "unknown")
        self.assertEqual(observed["missing_ids_by_first_unproven_boundary"], {
            "not-returned-by-polled-mf-tick": [422], "selected-generation-without-recorded-draw": [424],
        })
        context = observed["not_returned_poll_context"][422]
        self.assertEqual(context["returned_slots_before_after"], [421, 423])
        self.assertEqual(context["intervening_s_false"], 1)
        self.assertAlmostEqual(context["max_adjacent_poll_gap_ms"], 1000/30, places=3)
        self.assertTrue(observed["intentional_hold"]["marker_boundary"]["inside_timing_band"])
        clock = observed["media_clock"]
        self.assertEqual(clock["status"], "recorded-after-poll")
        self.assertAlmostEqual(clock["clock_read_bracket_us"]["p95"], 4)
        self.assertEqual(clock["expected_pts_vs_poll_time"], "unknown")
        self.assertEqual([row["mapped_slot"] for row in clock["reads_near_missing_slots"][422]], [421, 423])
        self.assertEqual([row["mapped_slot"] for row in clock["reads_near_missing_slots"][424]], [424])

    def test_missing_hold_endpoint_cannot_prove_local_interval(self):
        observed = review(*trace30(True, missing={306: "draw"}), RECEIPT, IDS30, 30, True)
        self.assertEqual(observed["intentional_hold"]["marker_boundary"], {"status": "unknown"})
        self.assertEqual(observed["app_output_control"], "unknown")

    def test_present_failure_inside_hold_does_not_prove_local_interval(self):
        trace, reference = trace30(True)
        trace["rows"][302-226]["hresult"] = 0x80004005
        observed = review(trace, reference, RECEIPT, IDS30, 30, True)
        self.assertEqual(observed["status"], "attributed-at-application-boundaries")
        self.assertEqual(observed["intentional_hold"]["marker_boundary"], {"status": "unknown"})
        self.assertEqual(observed["app_output_control"], "unknown")

    def test_wrong_mapping_and_unpaired_clock_fail_closed_independently(self):
        trace, reference = trace30(True, clock=True)
        trace["mf_stages"]["media_clock"]["samples"][0]["return_qpc"] = trace["mf_stages"]["ticks"][1]["tick_return_qpc"]+1
        observed = review(trace, reference, RECEIPT, IDS30, 30, True)
        self.assertEqual(observed["app_output_control"], "matched")
        self.assertEqual(observed["media_clock"]["status"], "unknown")
        self.assertEqual(review(trace, reference, RECEIPT, IDS30, 30, False)["status"], "unknown")
        trace["rows"][300-226].update(marker=300, marker_source_pts_ns=10_000_000_000)
        self.assertEqual(review(trace, reference, RECEIPT, IDS30, 30, True)["status"], "unknown")


if __name__ == "__main__":
    unittest.main()
