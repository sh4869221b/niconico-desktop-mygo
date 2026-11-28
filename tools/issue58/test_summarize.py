import unittest

from summarize import segment_ends, summarize


class TrialSummary(unittest.TestCase):
    def test_reports_video_transfer_separately_from_a_confirmed_clock(self):
        target = 80_000_000_000
        player = [
            dict(event="trial-start", trial=1, utc_ns=0, paused=True, ready=True),
            dict(event="seek", utc_ns=1_000_000_000, target_ns=target),
            dict(event="mf-seek", utc_ns=1_010_000_000, hresult=0),
            dict(event="sample", utc_ns=1_150_000_000, confirmed_position_ns=target, playing=False),
            dict(event="trial-end", trial=1, utc_ns=3_000_000_000),
        ]
        tick = dict(event="mf-frame", utc_ns=1_200_000_000, tick_hresult=1,
                    transferred=False, seeked_events=2, seeking=False, step_hresult=0)
        stale = dict(tick, tick_hresult=0, transferred=True, pts_100ns=100_000_000)
        arrived = dict(stale, utc_ns=1_400_000_000, pts_100ns=800_000_000)
        for frames, state, transfer_ms in (
            ([], "no_frame_trace_after_seek", None),
            ([tick], "no_new_picture_reported", None),
            ([dict(arrived, transferred=False)], "new_picture_not_transferred", None),
            ([stale], "only_outside_target_window_transferred", None),
            ([stale, arrived], "near_target_picture_transferred", 400),
        ):
            with self.subTest(state=state):
                trial, = summarize(player[:-1] + frames + player[-1:], [])
                self.assertEqual(trial["last_seek_to_confirmed_ms"], 150)
                self.assertIsNone(trial["last_seek_to_250ms_progress_ms"])
                observation = trial["frame_observations"]
                self.assertEqual(observation["transfer_state"], state)
                self.assertEqual(observation["last_seek_to_near_target_transfer_ms"], transfer_ms)
                self.assertEqual(observation["seek_command_results"], [0])

    def test_explains_missing_confirmation_without_inventing_a_resume_time(self):
        target = 408_855_000_000
        player = [
            dict(event="trial-start", trial=1, utc_ns=0, paused=False, ready=True),
            dict(event="seek", utc_ns=500_000_000, target_ns=target),
            dict(event="seek", utc_ns=1_000_000_000, target_ns=target),
            dict(event="sample", utc_ns=2_120_000_000, position_ns=target, buffering=True, playing=True),
            dict(event="sample", utc_ns=4_000_000_000, confirmed_position_ns=target + 3_000_000_000, playing=True),
            dict(event="sample", utc_ns=4_300_000_000, confirmed_position_ns=target + 3_300_000_000, playing=True),
            dict(event="trial-end", trial=1, utc_ns=9_000_000_000),
        ]
        trial, = summarize(player, [])
        self.assertEqual(trial["seek_calls"], 2)
        self.assertEqual(trial["distinct_seek_targets"], 1)
        self.assertEqual(trial["repeated_consecutive_seek_targets"], 1)
        self.assertIsNone(trial["last_seek_to_confirmed_ms"])
        self.assertIsNone(trial["last_seek_to_250ms_progress_ms"])
        observations = trial["seek_observations"]
        self.assertEqual(observations["confirmation_state"], "confirmed_outside_target_window")
        self.assertEqual(observations["first_reported_near_target_while_buffering_ms"], 1120)
        self.assertEqual(observations["closest_confirmed_position_offset_ms"], 3000)
        without_confirmation = [row for row in player if "confirmed_position_ns" not in row]
        trial, = summarize(without_confirmation, [])
        self.assertEqual(trial["seek_observations"]["confirmation_state"], "no_confirmed_nonbuffering_sample")
        self.assertIsNone(trial["last_seek_to_confirmed_ms"])

    def test_distinguishes_requested_target_from_prefetched_other_segments(self):
        segments = segment_ends(("#EXTM3U", "#EXTINF:2.000,", "seg000.ts",
                                 "#EXTINF:2.250,", "seg001.ts", "#EXT-X-ENDLIST"))
        player = [
            dict(event="trial-start", trial=1, utc_ns=20, paused=False, ready=True),
            dict(event="seek", utc_ns=21, target_ns=2_000_000_000),
            dict(event="trial-end", trial=1, utc_ns=30),
        ]
        earlier = dict(event="request", utc_ns=11, method="GET", path="/seg000.ts", range="", seq=1)
        within = dict(event="request", utc_ns=22, method="GET", path="/seg001.ts", range="bytes=0-", seq=2)
        result, = summarize(player, [earlier, within], segments)
        self.assertEqual(result["target_segment"], "/seg001.ts")
        self.assertEqual(result["target_gets_before_trial"], 0)
        self.assertEqual(result["target_gets_in_trial"], 1)
        self.assertEqual(result["target_first_get_range"], "bytes=0-")
        self.assertTrue(result["target_first_get_after_f8"])
        prefetched, = summarize(player, [earlier, within, dict(within, utc_ns=19, seq=3)], segments)
        self.assertEqual(prefetched["target_gets_before_trial"], 1)
        self.assertFalse(prefetched["target_first_get_after_f8"])
        simultaneous, = summarize(player, [earlier, within, dict(within, utc_ns=20, seq=3)], segments)
        self.assertFalse(simultaneous["target_first_get_after_f8"])

    def test_pending_position_and_paused_trial_are_not_counted_as_resume(self):
        player = [
            dict(event="trial-start", trial=1, utc_ns=0, paused=False, ready=True),
            dict(event="seek", utc_ns=1_000_000_000, target_ns=80_000_000_000),
            dict(event="sample", utc_ns=1_010_000_000, position_ns=80_000_000_000, playing=True),
            dict(event="sample", utc_ns=1_150_000_000, confirmed_position_ns=80_000_000_000, playing=True),
            dict(event="sample", utc_ns=1_410_000_000, confirmed_position_ns=80_260_000_000, playing=True),
            dict(event="trial-end", trial=1, utc_ns=2_000_000_000),
            dict(event="trial-start", trial=2, utc_ns=3_000_000_000, paused=True, ready=True),
            dict(event="seek", utc_ns=3_200_000_000, target_ns=20_000_000_000),
            dict(event="sample", utc_ns=3_400_000_000, confirmed_position_ns=20_000_000_000, playing=False),
            dict(event="trial-interrupted", trial=2, utc_ns=4_000_000_000),
        ]
        http = [dict(event="request", utc_ns=1_000_000_000 + seq, method="GET", path="/seg040.ts",
                     range="bytes=0-", seq=seq) for seq in (1, 2)]
        http.append(dict(event="response", request_id=1, outcome="client-disconnected"))
        played, paused = summarize(player, http)
        self.assertEqual(played["last_seek_to_confirmed_ms"], 150)
        self.assertEqual(played["last_seek_to_250ms_progress_ms"], 410)
        self.assertEqual(played["extra_gets_same_path_and_range"], 1)
        self.assertEqual(played["http_outcomes"]["client-disconnected"], 1)
        self.assertEqual(paused["last_seek_to_confirmed_ms"], 200)
        self.assertIsNone(paused["last_seek_to_250ms_progress_ms"])
        self.assertFalse(paused["closed_by_marker"])
