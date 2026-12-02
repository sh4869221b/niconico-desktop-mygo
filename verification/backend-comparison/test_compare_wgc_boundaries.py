import unittest

from compare_wgc_boundaries import DXGI_STATUS_OCCLUDED, SCHEMA, review
from test_review_wgc_preflight import MANIFEST, synthetic_summary


LIMITS = MANIFEST["admission"]


def frame(id):
    qpc = 1_000_000 + 166_667 * id
    return {
        "id": id, "generated_qpc": qpc, "draw_submitted_qpc": qpc + 10,
        "gpu_done_observed_qpc": qpc + 40,
        "present": [{"enter_qpc": qpc + 20, "return_qpc": qpc + 30, "hresult": 0}],
    }


def acquisition(id, seq):
    qpc = frame(id)["generated_qpc"]
    return {
        "seq": seq, "frame_qpc": qpc + 50, "callback_qpc": qpc + 60,
        "acquired_qpc": qpc + 70, "released_qpc": qpc + 80,
        "readback_started_qpc": qpc + 90, "decode_started_qpc": qpc + 100,
        "outcome": "decoded", "marker_id": id,
    }


def boundary_report():
    observed_ids = [id for id in range(90) if id != 54]
    clock = synthetic_summary()["cases"][0]["normalized_clock"]
    return {
        "schema": SCHEMA,
        "scope": dict.fromkeys((
            "own_synthetic_window_only", "same_run_window_and_fixture_verified", "planned_ids_verified",
            "producer_closed_no_record_loss", "capture_closed_and_drained_no_record_loss",
            "stage_and_same_acquisition_marker_provenance_verified",
        ), True),
        "planned_ids": list(range(90)),
        "producer_qpc_frequency_hz": clock["qpc_frequency_hz"],
        "observer_qpc_frequency_hz": clock["qpc_frequency_hz"],
        "normalized_clock": clock,
        "producer": [frame(id) for id in range(90)],
        "acquisitions": [acquisition(id, seq) for seq, id in enumerate(observed_ids, start=1)],
    }


class BoundaryReviewTests(unittest.TestCase):
    def test_89_of_90_after_s_ok_is_still_unlocalized(self):
        result = review(boundary_report(), LIMITS)
        self.assertEqual(result["ledger"], "reviewed")
        self.assertEqual(result["video_timing"], "unknown")
        self.assertEqual(result["observed_count"], 89)
        self.assertEqual(result["missing_markers"], [{
            "id": 54, "evidence": "present-s-ok-wgc-marker-unseen", "localized": False,
            "gpu_completion_observed": True, "present_s_ok": True,
            "present_attempts": 1, "present_occluded_attempts": 0,
        }])

    def test_closed_producer_locates_generation_draw_and_present_boundaries(self):
        for expected in ("no-generation-in-closed-ledger", "generated-no-draw-submission",
                         "draw-submitted-no-s-ok-present"):
            with self.subTest(expected=expected):
                data = boundary_report()
                row = data["producer"][54]
                if expected == "no-generation-in-closed-ledger":
                    data["producer"].pop(54)
                elif expected == "generated-no-draw-submission":
                    row.update(draw_submitted_qpc=None, gpu_done_observed_qpc=None, present=[])
                else:
                    row["present"][0]["hresult"] = DXGI_STATUS_OCCLUDED
                marker, = review(data, LIMITS)["missing_markers"]
                self.assertEqual(marker["evidence"], expected)
                self.assertTrue(marker["localized"])
                self.assertFalse(marker["present_s_ok"])
                self.assertEqual(marker["present_occluded_attempts"], int(expected == "draw-submitted-no-s-ok-present"))

    def test_unreadable_marker_is_localized_only_with_identity_on_same_acquisition(self):
        for secondary in (None, 54):
            with self.subTest(secondary=secondary):
                data = boundary_report()
                row = acquisition(54, 55)
                row.update(outcome="unreadable", marker_id=None, independent_marker_id=secondary)
                data["acquisitions"].insert(54, row)
                for index, item in enumerate(data["acquisitions"], start=1):
                    item["seq"] = index
                result = review(data, LIMITS)
                marker, = result["missing_markers"]
                self.assertEqual(marker["localized"], secondary is not None)
                self.assertEqual(result["unassigned_readback_or_decode_failures"], int(secondary is None))
                if secondary is not None:
                    self.assertEqual(marker["evidence"], "acquired-marker-primary-unreadable")

    def test_readback_loss_and_frame_work_before_release_are_separate(self):
        data = boundary_report()
        row = data["acquisitions"][53]
        row.update(outcome="readback-dropped", readback_started_qpc=row["acquired_qpc"],
                   decode_started_qpc=None, marker_id=None)
        result = review(data, LIMITS)
        self.assertEqual([m["id"] for m in result["missing_markers"]], [53, 54])
        self.assertTrue(all(not m["localized"] for m in result["missing_markers"]))
        self.assertEqual(result["unassigned_readback_or_decode_failures"], 1)
        self.assertEqual(result["acquisitions_with_readback_or_decode_started_before_release"], 1)

    def test_invalid_scope_clock_sequence_and_temporal_attribution_fail_closed(self):
        def future(report):
            row = report["acquisitions"][-1]
            row["frame_qpc"] = row["acquired_qpc"] + 10_001

        def stale(report):
            row = report["acquisitions"][-1]
            row["callback_qpc"] = None
            row["acquired_qpc"] = row["frame_qpc"] + 20_000_001
            row["released_qpc"] = row["acquired_qpc"] + 1
            row["readback_started_qpc"] = row["acquired_qpc"] + 2
            row["decode_started_qpc"] = row["acquired_qpc"] + 3

        failures = (
            ("scope-identity-or-ledger-completeness-unverified",
             lambda r: r["scope"].update(producer_closed_no_record_loss=False)),
            ("clock-basis-unverified", lambda r: r["normalized_clock"].update(same_qpc_axis_verified=False)),
            ("producer-qpc-frequency-mismatch", lambda r: r.update(producer_qpc_frequency_hz=1)),
            ("acquisition-sequence-gap", lambda r: r["acquisitions"].pop(40)),
            ("acquisition-clock-outside-limits", future),
            ("acquisition-clock-outside-limits", stale),
            ("capture-marker-without-prior-draw-evidence", lambda r: r["acquisitions"][0].update(marker_id=1)),
        )
        for reason, change in failures:
            with self.subTest(reason=reason):
                data = boundary_report()
                change(data)
                result = review(data, LIMITS)
                self.assertEqual((result["ledger"], result["reason"], result["missing_markers"]), ("unknown", reason, []))

    def test_historical_aggregate_alone_never_produces_a_localization(self):
        result = review(synthetic_summary(), LIMITS)
        self.assertEqual(result["ledger"], "unknown")
        self.assertEqual(result["missing_markers"], [])


if __name__ == "__main__":
    unittest.main()
