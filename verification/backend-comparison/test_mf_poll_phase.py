import unittest

from mf_poll_phase import CLOCK_SCHEMA, review
from test_analyze_output import IDS, RECEIPT
from test_attribute_mf import REFERENCE_DATA, trace_with_stages


TRACE_SHA = "e" * 64


def evidence(trace, lead=200):
    ticks = trace["mf_stages"]["ticks"]
    rows = []
    for tick in ticks[39:42]:
        q = tick["tick_return_qpc"]
        rows.append({"seq": tick["seq"], "tick_return_qpc": q,
                     "before_read_enter_qpc": q-10, "before_read_return_qpc": q-5,
                     "after_read_enter_qpc": q+5, "after_read_return_qpc": q+10,
                     "before_position_100ns": q-6+lead, "after_position_100ns": q+6+lead})
    return {"schema": CLOCK_SCHEMA, "trace_sha256": TRACE_SHA, "fixture_receipt_sha256": RECEIPT,
            "qpc_hz": trace["qpc_hz"], "source": "IMFMediaEngine.GetCurrentTime", "normalized_origin": "first-fixture-video-pts",
            "epoch_evidence_sha256": "f"*64, "continuity": "playing-1x-without-seek", "position_error_100ns": 1,
            "poll_samples": rows}


class PollPhaseTests(unittest.TestCase):
    def setUp(self):
        self.trace = trace_with_stages(mixed=True)

    def examine(self, clock=None):
        return review(self.trace, REFERENCE_DATA, RECEIPT, IDS, TRACE_SHA, clock, "f" * 64)

    def test_legacy_pts_and_qpc_still_have_no_playback_clock(self):
        result = self.examine()
        self.assertEqual(result["clock_qpc_status"], "unknown")
        self.assertEqual(result["not_returned_count"], 1)
        hole, = result["missing"]
        self.assertEqual(hole["expected_pts_vs_polls"], "unknown")
        self.assertEqual(hole["surrounding_returned_frame_ids"], [499, 501])
        self.assertEqual(hole["intervening_s_false_count"], 1)

    def test_clock_brackets_distinguish_adjacent_between_from_overlap(self):
        result = self.examine(evidence(self.trace))
        self.assertEqual(result["clock_qpc_status"], "verified-brackets")
        hole, = result["missing"]
        self.assertEqual(hole["expected_pts_vs_polls"], "strictly_between_adjacent_poll_returns")
        self.assertEqual(hole["adjacent_poll_seq"], [40, 41])
        result = self.examine(evidence(self.trace, lead=-30))
        self.assertEqual(result["missing"][0]["expected_pts_vs_polls"], "overlaps_poll_clock_bound")

    def test_mislabeled_clock_and_missing_intervening_poll_stay_unknown(self):
        clock = evidence(self.trace)
        clock["trace_sha256"] = "a" * 64
        result = self.examine(clock)
        self.assertEqual(result["clock_qpc_status"], "unknown")
        result = review(self.trace, REFERENCE_DATA, RECEIPT, IDS, TRACE_SHA, evidence(self.trace))
        self.assertEqual(result["clock_qpc_status"], "unknown")
        clock = evidence(self.trace)
        clock["poll_samples"].pop(1)
        result = self.examine(clock)
        self.assertEqual(result["missing"][0]["expected_pts_vs_polls"], "unknown")

    def test_inconsistent_rate_cannot_supply_playback_evidence(self):
        clock = evidence(self.trace)
        clock["poll_samples"][1]["before_position_100ns"] -= 100
        result = self.examine(clock)
        self.assertEqual(result["clock_qpc_status"], "unknown")


if __name__ == "__main__":
    unittest.main()
