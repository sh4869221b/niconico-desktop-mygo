from pathlib import Path
import unittest

from review_wgc_preflight import NATIVE_SCHEMA, REPORT_SCHEMA, review
from verify_pair import CLOCK_ERRORS, read_json


MANIFEST = read_json(Path(__file__).with_name("pair.json"))
CASES = MANIFEST["admission"]["required_synthetic_cases"]
SOURCE = "a" * 40


def synthetic_summary():
    scope = dict.fromkeys((
        "standalone_synthetic_only", "own_new_window_only", "cursor_capture_disabled_and_verified_by_program",
        "capture_border_not_disabled", "no_other_apps_or_audio_or_real_video_used", "normal_windows_privilege",
        "no_persistent_settings_install_or_security_change",
    ), True)
    scope["target_selection_argument_or_picker"] = False
    rows = []
    for case in CASES:
        native = {
            "Schema": NATIVE_SCHEMA, "Build": SOURCE, "Case": case, "SyntheticOnly": True, "WindowOnly": True,
            "RawFramesSaved": False, "AudioCaptured": False, "BorderDisabled": False, "OwnWindowClosed": True,
            "CaptureCloseCallsSucceeded": True, "CaseContractMatched": True, "EndMarkerSeen": True,
            "RawQPCFrequency": 10000000,
            **dict.fromkeys(("UnreadableVideo", "UnreadableHeartbeat", "MarkerTupleNotInGenerator",
                             "MissingSubmittedFrames", "MissingGeneratedFrames"), 0),
            "Counters": dict.fromkeys(("IdentityFailures", "PaintFailures", "GeneratorSkippedFrames",
                                       "RecordSequenceGaps", "ReadbackDrops", "TimestampFailures", "TimestampOrderErrors"), 0),
        }
        rows.append({"case": case, "attempts": 1, "anonymous_report": native})
    rows[0]["normalized_clock"] = {
        "same_qpc_axis_verified": True, "original_clock_gate_passed": True, "anchor_valid": True,
        "frequency_stable": True, "qpc_frequency_hz": 10000000, "max_lead_us": 1000, "max_age_us": 2000000,
        "app_media_anchor_used": False, "errors": dict.fromkeys(CLOCK_ERRORS, 0),
    }
    return {"schema": REPORT_SCHEMA, "source": SOURCE, "scope_review": scope, "cases": rows}


class ReviewWGCTests(unittest.TestCase):
    def test_all_controls_with_exact_clock_limits_still_only_self_window(self):
        result = review(synthetic_summary(), MANIFEST)
        self.assertEqual(result["synthetic_preflight"], "matched-self-window-only")
        self.assertEqual(result["mygo_video_timing"], "unknown")

    def test_lost_marker_and_unverified_clock_are_distinct_from_native_error(self):
        summary = synthetic_summary()
        normal = summary["cases"][0]
        del normal["normalized_clock"]
        native = normal["anonymous_report"]
        native.update(MissingSubmittedFrames=1, CaseContractMatched=False)
        native["Counters"].update({"FutureVsArrival": 7, "MapsBusy": 2, "Notifications": 100, "Acquisitions": 99})
        summary["cases"][1:] = [{"case": case, "attempts": 0} for case in CASES[1:]]
        result = review(summary, MANIFEST)
        reasons = result["cases"][0]["reasons"]
        self.assertIn("normal-marker-coverage-incomplete", reasons)
        self.assertIn("clock-basis-unverified", reasons)
        self.assertNotIn("native-api-error-reported", reasons)
        self.assertNotIn("normal-capture-integrity-not-verified", reasons)
        self.assertNotIn("normalized-clock-outside-limits-or-incomplete", reasons)
        self.assertEqual(result["cases"][0]["details"]["FutureVsArrival"], 7)
        self.assertTrue(all(case["reasons"] == ["not-run"] for case in result["cases"][1:]))
        self.assertEqual(result["reasons"], ["stop-at-normal-control"])

    def test_reject_normalized_lead_staleness_and_app_anchor_overages(self):
        for update in ({"max_lead_us": 1001}, {"max_age_us": 2000001},
                       {"app_media_anchor_used": True, "app_media_anchor_max_us": 100.1}):
            with self.subTest(update=update):
                summary = synthetic_summary()
                summary["cases"][0]["normalized_clock"].update(update)
                result = review(summary, MANIFEST)
                self.assertEqual(result["synthetic_preflight"], "unknown")
                self.assertIn("normalized-clock-outside-limits-or-incomplete", result["cases"][0]["reasons"])

    def test_scope_and_missing_adverse_control_cannot_qualify(self):
        summary = synthetic_summary()
        summary["scope_review"]["target_selection_argument_or_picker"] = True
        summary["cases"][0]["anonymous_report"]["ErrorStage"] = "example-stage"
        summary["cases"].pop()
        result = review(summary, MANIFEST)
        self.assertIn("standalone-self-window-scope-unverified", result["reasons"])
        self.assertIn("native-api-error-reported", result["cases"][0]["reasons"])
        self.assertEqual(result["cases"][-1]["reasons"], ["case-evidence-missing"])
        self.assertEqual(result["synthetic_preflight"], "unknown")


if __name__ == "__main__":
    unittest.main()
