import unittest

from summarize import resume_observations, segment_ends, summarize


class TrialSummary(unittest.TestCase):
    def test_wake_timeline_separates_retry_and_transfer_from_segment_fetches(self):
        second = 1_000_000_000
        release = second
        target = 3 * second
        config = dict(event="config", wake="retry", utc_ns=-1)
        start = dict(event="trial-start", trial=1, ready=True, paused=True, utc_ns=0)
        up = dict(event="pointer", kind="up", utc_ns=release)
        seek = dict(event="mf-seek", target_ns=target, engine_id=7, issued_seek=2, trace_sequence=1,
                    utc_ns=release+1, hresult=0)
        poll = dict(event="mf-paused-seek-poll", engine_id=7, issued_seek=2, utc_ns=release+second)
        transfer = dict(event="mf-frame", engine_id=7, issued_seek=2, utc_ns=release+2*second,
                        tick_hresult=0, pts_100ns=target//100, transferred=True)
        end = dict(event="trial-end", trial=1, utc_ns=release+26*second)
        paths = {name: f"/local-fixture-{name}.ts" for name in ("earlier", "target", "later", "outside")}
        segments = [(2*second, paths["earlier"]), (4*second, paths["target"]), (6*second, paths["later"])]

        def request(seq, elapsed, name, range_header):
            return dict(event="request", method="GET", path=paths[name], range=range_header, seq=seq, utc_ns=release+elapsed)

        http = [request(1, second//2, "target", "bytes=0-"), request(2, second, "earlier", ""),
                request(3, 2*second, "later", "bytes=128-"), request(4, 2*second+20_000_000, "outside", "bytes=-5"),
                request(5, 25*second, "later", "bytes=0-")]
        http.extend([
            dict(event="response", request_id=1, utc_ns=release+second+1, status=206, outcome="complete", bytes=1024),
            dict(event="response", request_id=2, utc_ns=release+2*second+1, status=200, outcome="client-disconnected", bytes=512),
            dict(event="response", request_id=3, utc_ns=release+25*second, status=206, outcome="complete", bytes=128),
        ])
        trial, = summarize([config, start, up, seek, poll, transfer, end], http, segments, 2010)
        wake = trial["wake_observations"]
        self.assertTrue(wake["player_trace_covers_24s"])
        timeline = wake["segment_http_timeline"]
        self.assertEqual(wake["segment_gets_after_release_24s"], 4)
        self.assertEqual(timeline["first_retry"]["before"]["by_segment"], {"target": 1})
        self.assertEqual(timeline["target_transfer"]["before"]["by_segment"], {"earlier": 1, "target": 1})
        self.assertEqual(timeline["target_transfer"]["before"]["by_status"], {200: 1, 206: 1})
        self.assertEqual(timeline["target_transfer"]["before"]["bytes_from_recorded_responses"], 1536)
        self.assertEqual(timeline["target_transfer"]["at_or_after"]["by_range"], {"nonzero_start": 1, "suffix": 1})
        self.assertEqual(timeline["matched_clock"]["before"]["gets"], 3)
        self.assertEqual(timeline["target_transfer"]["at_or_after"]["by_outcome"],
                         {"response-after-window": 1, "response-not-recorded": 1})
        self.assertEqual([r["relative_segment"] for r in timeline["requests"]], [0, -1, 1, None])
        self.assertEqual(timeline["requests"][0]["status"], 206)
        self.assertNotIn("local-fixture", str(timeline))

        near_but_not_matching = dict(transfer, pts_100ns=target//100 + 7_500_000, utc_ns=release+second)
        due = dict(poll, utc_ns=transfer["utc_ns"])
        trial, = summarize([config, start, up, seek, poll, near_but_not_matching, due, transfer, end], http, segments, 2010)
        completion = trial["wake_observations"]["paused_refresh_completion"]
        self.assertEqual(completion["matching_transfer_ms"], 2000)
        self.assertEqual(completion["bounded_polls_after_matching_transfer"], 0)
        self.assertEqual(completion["frame_calls_after_matching_transfer"], 0)
        self.assertEqual(completion["gets_started_after_last_frame"], 1)
        self.assertFalse(completion["later_seek_or_play"])

        moved = dict(transfer, utc_ns=release+3*second, transferred=False)
        play = dict(event="mf-playback-command", command="play", utc_ns=release+4*second, returned_utc_ns=release+4*second+1,
                    engine_id=7, hresult=0)
        trial, = summarize([config, start, up, seek, poll, transfer, dict(poll, utc_ns=moved["utc_ns"]), moved, play, end], http)
        completion = trial["wake_observations"]["paused_refresh_completion"]
        self.assertEqual(completion["bounded_polls_after_matching_transfer"], 1)
        self.assertEqual(completion["frame_calls_after_matching_transfer"], 1)
        self.assertEqual(completion["gets_started_after_last_frame"], 0)
        self.assertTrue(completion["later_seek_or_play"])

        idle, = summarize([dict(config, wake="idle"), start, up, seek, end], http[:2], segments, 2010)
        wake = idle["wake_observations"]
        self.assertIsNone(wake["paused_refresh_completion"])
        timeline = wake["segment_http_timeline"]
        self.assertIsNone(timeline["first_retry"])
        self.assertIsNone(timeline["target_transfer"])
        self.assertEqual(timeline["matched_clock"]["before"]["gets"], 2)

    def test_resume_requires_clock_and_changing_frames_beyond_play_return(self):
        unit = 1_000_000
        pause = dict(event="mf-playback-command", command="pause", hresult=0, engine_id=1, utc_ns=unit, returned_utc_ns=2*unit)
        play = dict(pause, command="play", utc_ns=4*unit, returned_utc_ns=5*unit)
        frozen = dict(event="sample", utc_ns=3*unit, confirmed_position_ns=100*unit, paused=True)
        no_progress = dict(frozen, utc_ns=7*unit, paused=False, playing=True)
        old_frame = dict(event="mf-frame", engine_id=1, transferred=True, pts_100ns=unit, utc_ns=6*unit)
        result = resume_observations([pause, play, old_frame], [frozen, no_progress])
        self.assertEqual(result["play_hresult"], 0)
        self.assertIsNone(result["play_to_250ms_clock_progress_ms"])
        self.assertIsNone(result["play_to_250ms_video_progress_ms"])
        advanced = dict(no_progress, confirmed_position_ns=400*unit, utc_ns=350*unit)
        new_frame = dict(old_frame, pts_100ns=4*unit, utc_ns=360*unit)
        result = resume_observations([pause, play, old_frame, new_frame], [frozen, no_progress, advanced])
        self.assertEqual(result["play_to_250ms_clock_progress_ms"], 345)
        self.assertEqual(result["play_to_250ms_video_progress_ms"], 355)

    def test_wake_control_separates_f9_frame_neutral_request_and_no_poll(self):
        second = 1_000_000_000
        target = 566 * second
        config = dict(event="config", wake="f9", utc_ns=-1)
        start = dict(event="trial-start", trial=1, ready=True, paused=True, utc_ns=0)
        up = dict(event="pointer", kind="up", utc_ns=second)
        seek = dict(event="mf-seek", target_ns=target, engine_id=1, issued_seek=2, trace_sequence=1,
                    utc_ns=second+1, hresult=0)
        notice = dict(event="mf-notice", utc_ns=4*second, has_wake=True, notice="seeked")
        early = dict(event="mf-frame", tick_hresult=1, transferred=False, engine_id=1, issued_seek=2, utc_ns=5*second)
        mark = dict(event="wake-f9-before-view", utc_ns=21*second)
        frame = dict(early, tick_hresult=0, pts_100ns=target//100, transferred=True, utc_ns=21*second+1)
        done = dict(event="wake-f9-after-view", utc_ns=21*second+2)
        end = dict(event="trial-end", trial=1, utc_ns=26*second)
        prefix = [config, start, up, seek, notice, early]
        f9_end = dict(end, utc_ns=21*second+3)
        late_get = dict(event="request", method="GET", range="bytes=0-", path="/seg283.ts", utc_ns=24*second, seq=1)
        trial, = summarize(prefix + [mark, frame, done, f9_end], [late_get])
        wake = trial["wake_observations"]
        self.assertTrue(wake["transfer_during_f9_view"])
        self.assertFalse(wake["player_trace_covers_24s"])
        self.assertEqual(wake["first_transfer_ms"], 20_000)
        self.assertEqual(wake["last_poll_before_control_ms"], 4000)
        self.assertEqual(wake["notices"], [dict(at_ms=3000, notice="seeked", has_wake=True)])
        self.assertEqual(trial["segment_gets"], 0)
        self.assertEqual(wake["segment_gets_after_release_24s"], 1)

        config["wake"] = "redraw"
        trial, = summarize(prefix + [dict(mark, event="wake-neutral-request"), frame, end], [])
        wake = trial["wake_observations"]
        self.assertEqual(wake["control_ms"], 20_000)
        self.assertEqual(wake["first_transfer_ms"], 20_000)
        self.assertFalse(wake["transfer_during_f9_view"])

        config["wake"] = "idle"
        trial, = summarize(prefix + [dict(frame, utc_ns=26*second), end], [])
        wake = trial["wake_observations"]
        self.assertIsNone(wake["first_ready_poll_ms"])
        self.assertIsNone(wake["first_transfer_ms"])
        self.assertEqual(wake["target_polls"], 1)

    def test_pointer_release_times_playback_and_held_seek_counts(self):
        second = 1_000_000_000
        target = 566 * second
        start = dict(event="trial-start", trial=1, utc_ns=0, ready=True, paused=False)
        down = dict(event="pointer", kind="down", utc_ns=second, paused=False)
        move = dict(down, kind="move", utc_ns=2 * second)
        up = dict(down, kind="up", utc_ns=3 * second, planned_ns=2 * second, target_ns=target)
        earlier = dict(event="seek", utc_ns=2 * second, target_ns=40 * second)
        last = dict(earlier, utc_ns=2_900_000_000, target_ns=target, source="slider-release")
        native_earlier = dict(earlier, event="mf-seek", issued_seek=1, trace_sequence=1, engine_id=1, hresult=0)
        native = dict(last, event="mf-seek", issued_seek=2, trace_sequence=2, engine_id=1, hresult=0)
        frame = dict(event="mf-frame", utc_ns=4 * second, tick_hresult=0, transferred=True,
                     pts_100ns=target // 100, issued_seek=2, engine_id=1, seeked_events=2)
        advanced = dict(frame, utc_ns=4_300_000_000, pts_100ns=frame["pts_100ns"] + 3_000_000)
        stale = dict(frame, utc_ns=3_900_000_000, pts_100ns=40 * second // 100, issued_seek=1)
        sample = dict(event="sample", utc_ns=4 * second, playing=True, paused=False, confirmed_position_ns=target)
        progress = dict(sample, utc_ns=4_300_000_000, confirmed_position_ns=target + 300_000_000)
        end = dict(event="trial-end", trial=1, utc_ns=23 * second, paused=False)
        request = dict(event="request", method="GET", range="bytes=0-", path="/seg283.ts")
        http = [dict(request, utc_ns=at * second, seq=i) for i, at in enumerate((2, 4, 5, 14))]
        rows = [start, down, move, earlier, last, native, up, stale, frame, sample, advanced, progress, end]
        trial, = summarize(rows, http)
        pointer = trial["pointer_observations"]
        self.assertEqual(pointer["state"], "complete")
        self.assertEqual(pointer["held_ms"], 2000)
        self.assertEqual(pointer["logical_seeks_while_held"], 2)
        self.assertEqual(pointer["logical_seeks_after_release"], 0)
        self.assertEqual(pointer["native_seeks_while_held"], 1)
        self.assertFalse(pointer["logical_and_native_targets_match"])
        matched, = summarize(rows[:4] + [native_earlier] + rows[4:], http)
        self.assertTrue(matched["pointer_observations"]["logical_and_native_targets_match"])
        self.assertEqual(pointer["logical_seek_sources"], {"unlabeled": 1, "slider-release": 1})
        self.assertTrue(pointer["target_matches_released_position"])
        self.assertEqual(pointer["first_final_target_pts_100ns"], frame["pts_100ns"])
        self.assertEqual(pointer["release_to_first_target_transfer_ms"], 1000)
        self.assertEqual(pointer["release_to_250ms_clock_progress_ms"], 1300)
        self.assertEqual(pointer["release_to_250ms_video_progress_ms"], 1300)
        self.assertEqual(pointer["segment_gets_after_release_10s"], 2)
        self.assertEqual(pointer["duplicate_url_range_after_release_10s"], 1)
        self.assertFalse(pointer["paused_throughout"])

        down["paused"] = up["paused"] = end["paused"] = sample["paused"] = True
        early_transfer = dict(frame, utc_ns=2_950_000_000)
        trial, = summarize([start, down, move, earlier, last, native, early_transfer, up, sample, end], [])
        pointer = trial["pointer_observations"]
        self.assertTrue(pointer["paused_throughout"])
        self.assertEqual(pointer["release_to_first_target_transfer_ms"], -50)
        self.assertIsNone(pointer["release_to_250ms_video_progress_ms"])
        self.assertIsNone(pointer["release_to_250ms_clock_progress_ms"])
        released = dict(last, utc_ns=3_001_000_000)
        native_released = dict(native, utc_ns=3_002_000_000)
        trial, = summarize([start, down, move, up, released, native_released, frame, sample, end], [])
        pointer = trial["pointer_observations"]
        self.assertEqual(pointer["logical_seeks_while_held"], 0)
        self.assertEqual(pointer["logical_seeks_after_release"], 1)
        self.assertEqual(pointer["native_seeks_after_release"], 1)
        self.assertTrue(pointer["logical_and_native_targets_match"])
        trial, = summarize([start, down, move, dict(event="pointer-abort", reason="focus lost", utc_ns=3 * second), end], [])
        self.assertEqual(trial["pointer_observations"], dict(state="aborted", reason="focus lost", events=2))

    def test_fixed_seek_detects_prior_target_transfer_and_native_order(self):
        first, second = 566_000_000_000, 530_000_000_000
        start = dict(event="trial-start", trial=1, utc_ns=0, ready=True, paused=True)
        fixed = dict(event="fixed-seek-start", utc_ns=1)
        seek = dict(event="mf-seek", engine_id=7, issued_seek=1, trace_sequence=1, returned_trace_sequence=2,
                    target_ns=first, hresult=0, utc_ns=10)
        tick = dict(event="mf-frame", engine_id=7, issued_seek=1, utc_ns=20, tick_hresult=1,
                    transferred=False, step_hresult=0, step_call_sequence=3, step_call_utc_ns=19, seeked_events=1)
        mark = dict(event="fixed-followup-seek", utc_ns=30)
        next_seek = dict(seek, issued_seek=2, trace_sequence=4, returned_trace_sequence=5, target_ns=second, utc_ns=31)
        done = dict(event="mf-step-completed", engine_id=7, trace_sequence=6, utc_ns=40)
        stale = dict(event="mf-frame", engine_id=7, issued_seek=2, utc_ns=1_000_000_031, tick_hresult=0,
                     pts_100ns=first // 100, transferred=True, seeked_events=2)
        arrived = dict(stale, utc_ns=2_000_000_031, pts_100ns=second // 100)
        end = dict(event="trial-end", trial=1, utc_ns=20_000_000_000, paused=True)
        get = dict(event="request", method="GET", path="/seg283.ts", range="bytes=0-", seq=1, utc_ns=25)
        http = [get, dict(get, path="/seg265.ts", seq=2, utc_ns=50)]
        app_seek = dict(event="seek", utc_ns=9, target_ns=first)
        app_next_seek = dict(event="seek", utc_ns=30, target_ns=second)
        rows = [start, fixed, app_seek, seek, tick, mark, app_next_seek, next_seek, done, stale, arrived, end]
        trial, = summarize(rows, http)
        self.assertEqual(trial["fixed_followup_order"], "followup_returned_before_completion")
        self.assertTrue(trial["paused_at_end"])
        self.assertEqual(trial["extra_gets_same_path_and_range"], 0)
        first_obs, latest = trial["issued_seek_observations"]
        self.assertEqual(first_obs["segment_gets_in_window"], 1)
        self.assertIsNone(first_obs["first_target_tick_ms"])
        self.assertEqual(latest["prior_target_transfers_100ns"], [first // 100])
        self.assertEqual(latest["first_target_tick_ms"], 2000)
        self.assertEqual(latest["first_target_transfer_ms"], 2000)
        self.assertEqual(latest["segment_gets_in_window"], 1)

        later_step = dict(tick, issued_seek=2, utc_ns=39, step_call_sequence=6)
        done["trace_sequence"] = 7
        trial, = summarize(rows[:8] + [later_step] + rows[8:], http)
        self.assertEqual(trial["fixed_followup_order"], "step_order_ambiguous")

        done["trace_sequence"] = 4
        next_seek["trace_sequence"], next_seek["returned_trace_sequence"] = 5, 6
        trial, = summarize(rows, http)
        self.assertEqual(trial["fixed_followup_order"], "followup_started_after_completion")

        play = dict(event="mf-playback-command", command="play", engine_id=7, trace_sequence=4,
                    returned_trace_sequence=5, hresult=0, utc_ns=31, returned_utc_ns=32)
        done["trace_sequence"] = 6
        sample = dict(event="sample", utc_ns=100_000_032, ready=True, playing=True, confirmed_position_ns=first)
        progress = dict(sample, utc_ns=400_000_032, confirmed_position_ns=first + 300_000_000)
        trial, = summarize([start, fixed, app_seek, seek, tick, dict(mark, event="fixed-followup-play"),
                            play, done, sample, progress, dict(end, paused=False)], [])
        self.assertEqual(trial["fixed_followup_order"], "followup_returned_before_completion")
        self.assertEqual(trial["play_return_to_250ms_progress_ms"], 400)

    def test_pairs_first_landed_decision_with_step_and_callback_order(self):
        target = 80_000_000_000
        start = dict(event="trial-start", trial=1, utc_ns=0, paused=True, ready=True)
        seek = dict(event="seek", utc_ns=1_000_000_000, target_ns=target)
        same_clock = dict(event="sample", utc_ns=1_070_000_000, confirmed_position_ns=target, paused=True)
        frame = dict(event="mf-frame", engine_id=7, utc_ns=1_200_000_000, seeked_events=4, transferred=False,
                     landing_hint=True, tick_hresult=1, seeking=True, sentinel_pts=None, has_extension=None,
                     paused_at_step_check=None, landing_step_decision="still_seeking")
        end = dict(event="trial-end", trial=1, utc_ns=18_000_000_000)
        decoded = dict(frame, utc_ns=1_300_000_000, tick_hresult=0, pts_100ns=800_000_000,
                       seeking=None, landing_step_decision="fresh_picture")
        no_picture = dict(frame, utc_ns=3_000_000_000, landing_hint=False,
                          landing_step_decision="not_landed", seeking=None)
        stale, = summarize([start, seek, same_clock, frame, decoded, no_picture, end], [])
        observed = stale["frame_observations"]
        self.assertEqual(observed["transfer_state"], "new_picture_not_transferred")
        self.assertEqual(observed["first_landed_poll"]["seeking"], True)
        self.assertIsNone(observed["first_consumed_landing_poll"]["seeking"])
        self.assertIsNone(observed["first_consumed_landing_poll"]["sentinel_pts"])
        self.assertEqual(observed["frame_step_calls"], [])
        self.assertEqual(observed["frame_step_completions"], [])
        self.assertEqual(stale["last_seek_to_confirmed_ms"], 70)

        no_sentinel = dict(frame, seeking=False, sentinel_pts=False, landing_step_decision="no_sentinel")
        stalled, = summarize([start, seek, same_clock, no_sentinel, no_picture, end], [])
        observed = stalled["frame_observations"]["first_consumed_landing_poll"]
        self.assertIs(observed["sentinel_pts"], False)
        self.assertIsNone(observed["has_extension"])

        step = dict(frame, utc_ns=1_410_000_000, seeking=False, sentinel_pts=True, has_extension=True,
                    paused_at_step_check=True, landing_step_decision="step_called", step_hresult=0,
                    step_call_sequence=18, step_call_utc_ns=1_390_000_000)
        completed = dict(event="mf-step-completed", engine_id=7, utc_ns=1_400_000_000, trace_sequence=19)
        shown = dict(decoded, utc_ns=1_460_000_000, transferred=True, landing_hint=False,
                     landing_step_decision="not_landed")
        late = dict(completed, utc_ns=20_000_000_000, trace_sequence=20)
        success, = summarize([start, seek, same_clock, frame, completed, step, shown, end, late], [])
        observed = success["frame_observations"]
        self.assertEqual(observed["first_consumed_landing_poll"]["seeking"], False)
        self.assertEqual(observed["first_consumed_landing_poll"]["sentinel_pts"], True)
        self.assertEqual(observed["first_consumed_landing_poll"]["paused_at_step_check"], True)
        self.assertEqual(observed["frame_step_calls"], [dict(engine_id=7, trace_sequence=18, utc_ns=1_390_000_000, hresult=0)])
        self.assertEqual(observed["frame_step_completions"], [dict(engine_id=7, trace_sequence=19, utc_ns=1_400_000_000)])
        self.assertEqual(observed["last_seek_to_near_target_transfer_ms"], 460)

        suppressed = dict(frame, utc_ns=1_410_000_000, seeking=False, sentinel_pts=True, has_extension=True,
                          paused_at_step_check=True, landing_step_decision="step_suppressed")
        compared, = summarize([start, seek, same_clock, frame, suppressed, shown, end], [])
        observed = compared["frame_observations"]
        self.assertEqual(observed["first_consumed_landing_poll"]["landing_step_decision"], "step_suppressed")
        self.assertEqual(observed["frame_step_calls"], [])
        self.assertEqual(observed["last_seek_to_near_target_transfer_ms"], 460)

        play = dict(event="mf-playback-command", command="play", engine_id=7, utc_ns=1_395_000_000,
                    trace_sequence=19, hresult=0, returned_trace_sequence=20, returned_utc_ns=1_397_000_000)
        completed["trace_sequence"] = 21
        raced, = summarize([start, seek, same_clock, frame, completed, play, step, shown, end], [])
        observed = raced["frame_observations"]
        self.assertLess(observed["frame_step_calls"][0]["trace_sequence"], observed["playback_commands"][0]["trace_sequence"])
        self.assertLess(observed["playback_commands"][0]["returned_trace_sequence"],
                        observed["frame_step_completions"][0]["trace_sequence"])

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
