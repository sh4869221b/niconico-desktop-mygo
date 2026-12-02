import copy
from pathlib import Path
import unittest

from verify_pair import assess, read_json, template


MANIFEST = read_json(Path(__file__).with_name("pair.json"))
EXE_HASH = "a" * 64
FIXTURE_HASH = "b" * 64


def synthetic_pair():
    pair = template(MANIFEST)
    for run in pair["runs"]:
        run.update(verified_backend=run["lane"], candidate_sha=MANIFEST["candidate"]["sha"],
                   exe_sha256=EXE_HASH, fixture_receipt_sha256=FIXTURE_HASH,
                   verified_entry_playlist="master.m3u8", verified_native_size=[1920, 1080],
                   verified_frame_rate=60, first_source_position_zero=True,
                   controls=copy.deepcopy(MANIFEST["controls"]))
        run["geometry"].update(outer_xywh_px=[80, 80, 1100, 760], client_xywh_px=[88, 119, 1084, 713],
                               dwm_visible_xywh_px=[88, 88, 1084, 744], video_xywh_px=[100, 200, 768, 432],
                               marker_xywh_px=[196, 578, 384, 54], danmaku_origin_xy_px=[100, 200])
        run["display"].update(dpi=96, refresh_millihz=60000, same_monitor_verified=True)
        wgc = run["wgc"]
        wgc.update(scope="window-only", observer_sha256="c" * 64, config_sha256="d" * 64,
                   scope_verified=True, target_window_verified=True, window_unoccluded=True,
                   original_gate_passed=True, independent_movie_frames_verified=True,
                   independent_ui_witness_verified=True, matched_observer_load_verified=True)
        wgc["calibration"] = dict.fromkeys(wgc["calibration"], True)
        wgc["capture_errors"] = dict.fromkeys(wgc["capture_errors"], 0)
        wgc["clock"].update(qpc_frequency_hz=10000000, anchor_valid=True, frequency_stable=True,
                            max_lead_us=1000, max_age_us=2000000, app_media_anchor_used=True,
                            app_media_anchor_max_us=100, errors=dict.fromkeys(wgc["clock"]["errors"], 0))
        first, last = MANIFEST["fixture"]["content_frame_ids_inclusive"]
        wgc["marker_ids"] = list(range(first, last + 1))
    return pair


def synthetic_motion(animations=False):
    receipts = {}
    for lane in MANIFEST["pair_order"]:
        sample = {"mygo_reduce_motion": not animations, "danmaku_shown": True, "danmaku_policy": "show"}
        receipts[lane] = {
            "schema": MANIFEST["danmaku_diagnostic"]["receipt_schema"], "backend": lane,
            "windows_animations_at_start": animations, "windows_animations_at_finish": animations,
            "fixture_override_applied": True, "display_state_changed": False,
            "first": sample.copy(), "last": sample.copy(),
        }
    return receipts


class VerifyPairTests(unittest.TestCase):
    def assess(self, pair, receipts=None):
        if receipts is None:
            receipts = synthetic_motion()
        return assess(MANIFEST, pair, EXE_HASH, FIXTURE_HASH, receipts)

    def test_synthetic_valid_pair_accepts_exact_limits(self):
        result = self.assess(synthetic_pair())
        self.assertEqual(result["video_timing"], "qualified-for-short-pair")
        self.assertEqual(result["reasons"], [])
        self.assertEqual(result["danmaku_condition"], "matched")
        self.assertEqual(result["audio_clock"], {"mf": "unknown", "libmpv-d3d11": "unknown"})

    def test_empty_template_is_unknown(self):
        self.assertEqual(self.assess(template(MANIFEST))["video_timing"], "unknown")

    def test_synthetic_errors_fail_closed(self):
        mutators = (
            ("normal calibration", lambda trial: trial["wgc"]["calibration"].update(normal=False), "synthetic calibration"),
            ("200 ms hold calibration", lambda trial: trial["wgc"]["calibration"].update(hold200=None), "synthetic calibration"),
            ("missing marker", lambda trial: trial["wgc"]["marker_ids"].pop(54), "marker coverage"),
            ("non-video heartbeat only", lambda trial: trial["wgc"].update(marker_ids=[480] * 600), "marker coverage"),
            ("row parity or guard error", lambda trial: trial["wgc"]["capture_errors"].update(unreadable_markers=1), "capture loss"),
            ("future lead", lambda trial: trial["wgc"]["clock"].update(max_lead_us=1001), "clock evidence"),
            ("stale capture", lambda trial: trial["wgc"]["clock"].update(max_age_us=2000001), "clock evidence"),
            ("anchor bracket", lambda trial: trial["wgc"]["clock"].update(app_media_anchor_max_us=100.1), "clock evidence"),
            ("desktop capture", lambda trial: trial["wgc"].update(scope="desktop"), "window-only WGC"),
            ("missing scope receipt", lambda trial: trial["wgc"].update(scope_verified=None), "window-only WGC"),
            ("observer load differs", lambda trial: trial["wgc"].update(config_sha256="e" * 64), "observer configuration"),
            ("video shifted within same window", lambda trial: trial["geometry"].update(video_xywh_px=[100, 201, 768, 432]), "physical geometry"),
            ("danmaku coordinate changed", lambda trial: trial["geometry"].update(danmaku_origin_xy_px=[101, 200]), "physical geometry"),
            ("old profile", lambda trial: trial.update(verified_native_size=[640, 480]), "fixed high stream"),
            ("midrun quality change", lambda trial: trial["controls"].update(quality_changes=1), "shared controls"),
            ("different executable", lambda trial: trial.update(exe_sha256="f" * 64), "executable"),
        )
        for name, mutate, reason in mutators:
            with self.subTest(name=name):
                pair = synthetic_pair()
                mutate(pair["runs"][1])
                result = self.assess(pair)
                self.assertEqual(result["video_timing"], "unknown")
                self.assertTrue(any(reason in part for part in result["reasons"]), result)

    def test_ui_and_audio_witnesses_do_not_substitute_for_video(self):
        pair = synthetic_pair()
        mf, mpv = pair["runs"]
        mf["observations"].update(audio_clock_verified=True, audio_clock_source="qualified-process-audio-clock",
                                  audio_clock_samples_ms=[9000, 9000])
        mpv["observations"].update(ui_danmaku_verified=True, audio_clock_verified=True,
                                   audio_clock_source="libmpv-audio-pts", audio_clock_samples_ms=[9000, 9100])
        mpv["wgc"]["marker_ids"] = [480] * 600
        result = self.assess(pair)
        self.assertEqual(result["video_timing"], "unknown")
        self.assertEqual(result["ui_danmaku"], {"mf": "unknown", "libmpv-d3d11": "observed"})
        self.assertEqual(result["audio_clock"], {"mf": "unknown", "libmpv-d3d11": "advancing"})

    def test_motion_receipts_must_match_both_lanes(self):
        self.assertEqual(self.assess(synthetic_pair(), synthetic_motion(True))["danmaku_condition"], "matched")
        self.assertEqual(self.assess(synthetic_pair(), {})["video_timing"], "unknown")
        for key, value in (
            ("windows_animations_at_start", None),
            ("windows_animations_at_finish", True),
            ("fixture_override_applied", False),
            ("display_state_changed", True),
            ("first", None),
            ("last", {"mygo_reduce_motion": False, "danmaku_shown": True, "danmaku_policy": "show"}),
            ("last", {"mygo_reduce_motion": True, "danmaku_shown": False, "danmaku_policy": "hide"}),
            ("backend", "mf"),
        ):
            with self.subTest(key=key, value=value):
                receipts = synthetic_motion()
                receipts["libmpv-d3d11"][key] = value
                result = self.assess(synthetic_pair(), receipts)
                self.assertEqual(result["danmaku_condition"], "unknown")
                self.assertEqual(result["video_timing"], "unknown")
        receipts = synthetic_motion()
        receipts["libmpv-d3d11"] = synthetic_motion(True)["libmpv-d3d11"]
        result = self.assess(synthetic_pair(), receipts)
        self.assertEqual(result["video_timing"], "unknown")
        self.assertIn("original Windows animation state differs between lanes", result["reasons"])

    def test_reordered_or_repeated_trials_fail(self):
        pair = synthetic_pair()
        pair["runs"].reverse()
        self.assertEqual(self.assess(pair)["video_timing"], "unknown")
        pair["runs"].append(pair["runs"][0])
        self.assertEqual(self.assess(pair)["video_timing"], "unknown")


if __name__ == "__main__":
    unittest.main()
