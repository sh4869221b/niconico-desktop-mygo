import unittest

from analyze_output import assess, compare, manifest_for_fps
from make_fixture import hold_frames
from test_analyze_output import IDS, MANIFEST, RECEIPT, make_trace, motion


IDS30 = (240, 539)
CONFIG30 = manifest_for_fps(MANIFEST, 30)


def metronome_trace(lane="mf", held=False):
    trace = make_trace(lane=lane)
    trace["fixture_fps"] = 30
    rows = []
    treatment = hold_frames(30)
    for slot in range(239, 541):
        marker = treatment["replacement"] if held and treatment["first"] <= slot <= treatment["last"] else slot
        qpc = slot * trace["qpc_hz"] // 30
        rows.append({"seq": len(rows) + 1, "video_ref": len(rows) + 1, "draw_qpc": qpc,
                     "present_enter_qpc": qpc + 20, "present_return_qpc": qpc + 50, "attempts": 1,
                     "hresult": 0, "marker": marker, "marker_source_pts_ns": marker * 10**9 // 30})
    trace["rows"] = rows
    return trace


class Metronome30Tests(unittest.TestCase):
    def test_cadence_profile_has_independent_counts(self):
        self.assertEqual(CONFIG30["fixture"]["content_frame_ids_inclusive"], list(IDS30))
        self.assertEqual(MANIFEST["fixture"]["content_frame_ids_inclusive"], list(IDS))
        treatment = hold_frames(30)
        self.assertEqual(treatment, {"first": 300, "last": 305, "replacement": 299})
        self.assertEqual((treatment["last"] + 1 - treatment["first"]) * 1000 // 30, 200)

    def test_normal_and_held_pairs_with_exact_known_gap(self):
        for held, count in ((False, 300), (True, 294)):
            traces = [metronome_trace("mf", held), metronome_trace("libmpv-d3d11", held)]
            result = compare(traces, RECEIPT, IDS30, held, [motion("mf"), motion("libmpv-d3d11")], CONFIG30)
            self.assertEqual((result["status"], result["control"], result["fixture_fps"]),
                             ("measured-app-output-pair", "matched", 30))
            for item in result["runs"]:
                self.assertEqual(item["new_video_submissions"], count)
                if held:
                    gap, = item["gaps"]
                    self.assertEqual((gap["from"], gap["to"]), (299, 306))
                    self.assertAlmostEqual(gap["present_return_ms"], 7000 / 30, places=3)
                    self.assertAlmostEqual(item["hold_excess_ms"], 200, places=3)
                else:
                    self.assertEqual(item["gaps"], [])

    def test_wrong_cadence_missing_id_and_wrong_hold_cannot_pass(self):
        trace = metronome_trace()
        self.assertEqual(assess(trace, RECEIPT, IDS, False)["status"], "unknown")
        self.assertEqual(assess(make_trace(), RECEIPT, IDS30, False, 30)["status"], "unknown")
        trace["rows"].pop(50)
        for i, row in enumerate(trace["rows"], 1):
            row["seq"] = row["video_ref"] = i
        self.assertEqual(assess(trace, RECEIPT, IDS30, False, 30)["status"], "unknown")
        self.assertEqual(assess(metronome_trace(held=True), RECEIPT, IDS30, False, 30)["status"], "unknown")
        self.assertEqual(assess(metronome_trace(), RECEIPT, IDS30, True, 30)["status"], "unknown")


if __name__ == "__main__":
    unittest.main()
