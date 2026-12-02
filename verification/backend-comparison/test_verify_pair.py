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


class VerifyPairTests(unittest.TestCase):
    def assess(self, pair):
        return assess(MANIFEST, pair, EXE_HASH, FIXTURE_HASH)

    def test_synthetic_valid_pair_accepts_exact_limits(self):
        result = self.assess(synthetic_pair())
        self.assertEqual(result["video_timing"], "qualified-for-short-pair")
        self.assertEqual(result["reasons"], [])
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

    def test_reordered_or_repeated_trials_fail(self):
        pair = synthetic_pair()
        pair["runs"].reverse()
        self.assertEqual(self.assess(pair)["video_timing"], "unknown")
        pair["runs"].append(pair["runs"][0])
        self.assertEqual(self.assess(pair)["video_timing"], "unknown")


if __name__ == "__main__":
    unittest.main()
