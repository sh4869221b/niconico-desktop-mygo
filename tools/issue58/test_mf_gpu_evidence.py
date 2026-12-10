import unittest

from mf_gpu_evidence import compare, startup_observation


class MFGPUEvidenceTest(unittest.TestCase):
    def setUp(self):
        adapter = {"luid": "0x00000004_0x00000013", "software": False}
        self.engine = {
            "mf_device": adapter, "device_status": "ready", "renderer_adapter": adapter,
            "renderer_adapter_changed": False, "shared_views": 15,
            "first_picture_us": 14, "startup_released_us": 28,
        }
        self.app = {
            "run": "synthetic-run", "pid": 1234, "mode": "baseline", "policy": "required",
            "startup_only": False, "startup_ok": True,
            "engines": {"1": self.engine}, "closed_engines": {"1": True},
        }
        phase = {
            "complete": True, "luid": adapter["luid"], "video_decode_submissions": 20,
            "decoder_clsid": "11111111-2222-3333-4444-555555555555", "software_outputs": 0,
        }
        self.trace = {k: self.app[k] for k in ("run", "pid", "mode")}
        self.trace["engines"] = {"1": {"playback": phase.copy(), "after_seek": phase.copy()}}

    def check(self, required, decode, delivery):
        report = compare(self.app, self.trace)
        self.assertEqual(report["gpu_required"], required)
        self.assertEqual(report["engines"]["1"]["decode"], decode)
        self.assertEqual(report["engines"]["1"]["delivery"], delivery)

    def test_hardware_shared(self):
        self.check("pass", "hardware", "gpu_shared_bgra_no_app_cpu_copy")

    def test_hardware_cpu_readback(self):
        self.engine.update(shared_views=0, raster_rgba_views=6, staging_copies=6, readback_rgba=6)
        self.check("pass", "hardware", "cpu_rgba_from_readback")

    def test_staging_without_rgba_is_not_zero_copy(self):
        self.engine.update(staging_copies=3)
        self.check("pass", "hardware", "shared_bgra_with_readback_activity")

    def test_gpu_display_with_cpu_decoder_fails(self):
        for phase in self.trace["engines"]["1"].values():
            phase.update(video_decode_submissions=0, software_outputs=40)
        self.check("fail", "software", "gpu_display_only")

    def test_fallback_after_seek_fails(self):
        self.trace["engines"]["1"]["after_seek"].update(video_decode_submissions=0, software_outputs=15)
        self.check("fail", "mixed", "gpu_shared_bgra_decode_unverified")

    def test_hardware_and_software_in_one_phase_fails(self):
        self.trace["engines"]["1"]["playback"].update(software_outputs=2)
        self.check("fail", "mixed", "gpu_shared_bgra_decode_unverified")

    def test_missing_windows_trace_fails(self):
        self.trace = {}
        self.check("fail", "unverified", "gpu_shared_bgra_decode_unverified")

    def test_mismatched_adapter_fails(self):
        self.trace["engines"]["1"]["after_seek"]["luid"] = "0x00000004_0x00000055"
        self.check("fail", "unverified", "gpu_shared_bgra_decode_unverified")

    def test_unknown_decoder_or_incomplete_trace_fails(self):
        phases = self.trace["engines"]["1"]
        phases["playback"]["decoder_clsid"] = ""
        phases["after_seek"]["complete"] = False
        self.check("fail", "unverified", "gpu_shared_bgra_decode_unverified")

    def test_unknown_software_output_count_fails(self):
        del self.trace["engines"]["1"]["after_seek"]["software_outputs"]
        self.check("fail", "unverified", "gpu_shared_bgra_decode_unverified")

    def test_device_failure_and_warp_fail(self):
        for device_state, software in (("device_unavailable", False), ("ready", True)):
            with self.subTest(device_state=device_state, software=software):
                self.engine.update(device_status=device_state, shared_views=0, mf_device={"software": software})
                self.check("fail", "unverified", "no_frame_at_draw")

    def test_startup_and_shutdown_are_checked_separately(self):
        self.app.update(startup_ok=False, closed_engines={})
        report = compare(self.app, self.trace)
        self.assertEqual(report["failures"], [
            "normal player startup failed or was not measured", "engine 1: shutdown unconfirmed",
        ])
        self.assertEqual(report["engines"]["1"]["decode"], "hardware")

    def test_other_runs_do_not_supply_decoder_evidence(self):
        self.trace["pid"] += 1
        with self.assertRaisesRegex(ValueError, "different runs"):
            compare(self.app, self.trace)

    def test_startup_milestones_distinguish_readback_from_preparation(self):
        del self.engine["first_picture_us"], self.engine["startup_released_us"]
        self.assertEqual(startup_observation(self.engine), "no_prepared_picture_before_any_readback")
        self.engine.update(first_picture_us=15)
        self.assertEqual(startup_observation(self.engine), "prepared_picture_no_draw_or_readback")
        self.engine.update(first_readback_request_us=20)
        self.assertEqual(startup_observation(self.engine), "prepared_picture_readback_before_draw")
        self.engine.update(first_shared_view_us=25)
        self.assertEqual(startup_observation(self.engine), "draw_input_startup_unreleased")
        self.engine.update(startup_released_us=28)
        self.assertEqual(startup_observation(self.engine), "released")

    def test_probe_result_is_not_a_strict_pass(self):
        self.app["startup_probe"] = "first-readback"
        self.check("fail", "hardware", "gpu_shared_bgra_no_app_cpu_copy")


if __name__ == "__main__":
    unittest.main()
