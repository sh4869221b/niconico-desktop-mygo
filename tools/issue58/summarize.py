"""Summarize marked local HLS trials using Windows player and server JSONL."""
import argparse
from collections import Counter
from decimal import Decimal
import json
from pathlib import Path
import re

TARGET_TOLERANCE_NS = 2_000_000_000


def read_rows(path):
    with path.open(encoding="utf-8-sig") as log:
        return [json.loads(line) for line in log if line.strip()]


def ms(ns):
    return round(ns / 1_000_000, 2)


def playback_timing(seeks, samples, paused):
    if not seeks:
        return None, None
    last = seeks[-1]
    confirmed_ms = None
    movement_start = None
    for row in samples:
        if row["utc_ns"] < last["utc_ns"]:
            continue
        position = row.get("confirmed_position_ns")
        if position is None or row.get("buffering") or row.get("failure"):
            movement_start = None
            continue
        near_target = abs(position - last["target_ns"]) <= TARGET_TOLERANCE_NS
        if confirmed_ms is None and near_target:
            confirmed_ms = ms(row["utc_ns"] - last["utc_ns"])
        if paused or not row.get("playing"):
            movement_start = None
            continue
        if movement_start is not None and position < movement_start:
            movement_start = None
        if movement_start is None and near_target:
            movement_start = position
        if movement_start is not None and position - movement_start >= 250_000_000:
            return confirmed_ms, ms(row["utc_ns"] - last["utc_ns"])
    return confirmed_ms, None


def seek_observations(seeks, samples):
    if not seeks:
        return dict(confirmation_state="no_seek")
    last = seeks[-1]
    after = [row for row in samples if row["utc_ns"] >= last["utc_ns"]]
    buffered = [row for row in after if row.get("buffering") and not row.get("failure")]
    confirmed = [row for row in after if row.get("confirmed_position_ns") is not None
                 and not row.get("buffering") and not row.get("failure")]
    buffered_near_target = next((row for row in buffered if row.get("position_ns") is not None
                                 and abs(row["position_ns"] - last["target_ns"]) <= TARGET_TOLERANCE_NS), None)
    closest_confirmed = min(confirmed, key=lambda row: abs(row["confirmed_position_ns"] - last["target_ns"]), default=None)
    offset = closest_confirmed["confirmed_position_ns"] - last["target_ns"] if closest_confirmed else None
    if not after:
        state = "no_samples_after_seek"
    elif offset is None:
        state = "no_confirmed_nonbuffering_sample"
    elif abs(offset) > TARGET_TOLERANCE_NS:
        state = "confirmed_outside_target_window"
    else:
        state = "confirmed_near_target"
    return dict(
        confirmation_state=state, samples_after_seek=len(after), buffering_samples=len(buffered),
        confirmed_nonbuffering_samples=len(confirmed),
        last_sample_after_seek_ms=ms(after[-1]["utc_ns"] - last["utc_ns"]) if after else None,
        first_reported_near_target_while_buffering_ms=ms(buffered_near_target["utc_ns"] - last["utc_ns"])
        if buffered_near_target else None,
        closest_confirmed_position_offset_ms=ms(offset) if offset is not None else None,
    )


def frame_observations(seeks, events):
    if not seeks:
        return dict(transfer_state="no_seek")
    seek = seeks[-1]
    after = [row for row in events if row["utc_ns"] >= seek["utc_ns"]]
    frames = [row for row in after if row["event"] == "mf-frame"]
    ready = [row for row in frames if row["tick_hresult"] == 0]
    transferred = [row for row in ready if row["transferred"]]
    near = next((row for row in transferred
                 if abs(row["pts_100ns"] * 100 - seek["target_ns"]) <= TARGET_TOLERANCE_NS), None)
    if not frames:
        state = "no_frame_trace_after_seek"
    elif not ready:
        state = "no_new_picture_reported"
    elif not transferred:
        state = "new_picture_not_transferred"
    elif near is None:
        state = "only_outside_target_window_transferred"
    else:
        state = "near_target_picture_transferred"
    landed_polls = [row for row in frames if row.get("landing_hint")]
    first_landed = next(iter(landed_polls), None)
    consumed = next((row for row in landed_polls if row.get("landing_step_decision")
                     not in (None, "still_seeking")), None)

    def describe_poll(row):
        if row is None:
            return None
        keys = ("landing_step_decision", "tick_hresult", "pts_100ns", "transferred", "seeking",
                "sentinel_pts", "has_extension", "paused_at_step_check", "seeked_events")
        return dict(after_seek_ms=ms(row["utc_ns"] - seek["utc_ns"]),
                    **{key: row.get(key) for key in keys})

    return dict(
        transfer_state=state, tick_results=Counter(row["tick_hresult"] for row in frames),
        seek_command_results=[row["hresult"] for row in after if row["event"] == "mf-seek"],
        frame_step_results=[row["step_hresult"] for row in frames if "step_hresult" in row],
        last_tick_after_seek_ms=ms(frames[-1]["utc_ns"] - seek["utc_ns"]) if frames else None,
        last_seeked_event_count=frames[-1]["seeked_events"] if frames else None,
        last_tick_seeking=frames[-1].get("seeking") if frames else None,
        last_seek_to_near_target_transfer_ms=ms(near["utc_ns"] - seek["utc_ns"]) if near else None,
        first_landed_poll=describe_poll(first_landed),
        first_consumed_landing_poll=describe_poll(consumed),
        frame_step_calls=[dict(engine_id=row["engine_id"], trace_sequence=row["step_call_sequence"],
                               utc_ns=row["step_call_utc_ns"], hresult=row["step_hresult"])
                          for row in frames if "step_call_sequence" in row],
        frame_step_completions=[dict(engine_id=row["engine_id"], trace_sequence=row["trace_sequence"], utc_ns=row["utc_ns"])
                                for row in after if row["event"] == "mf-step-completed"],
        playback_commands=[dict(engine_id=row["engine_id"], trace_sequence=row["trace_sequence"],
                                utc_ns=row["utc_ns"], command=row["command"], hresult=row["hresult"],
                                returned_trace_sequence=row["returned_trace_sequence"], returned_utc_ns=row["returned_utc_ns"])
                           for row in after if row["event"] == "mf-playback-command"],
        dropped_frame_step_callbacks=sum(row["dropped"] for row in after if row["event"] == "mf-step-trace-overflow"),
    )


def issued_seek_observations(events, requests):
    seeks = sorted((r for r in events if r["event"] == "mf-seek" and "issued_seek" in r),
                   key=lambda r: r["trace_sequence"])
    observations = []
    for i, seek in enumerate(seeks):
        target = seek["target_ns"]
        frames = [r for r in events if r["event"] == "mf-frame" and r.get("engine_id") == seek["engine_id"]
                  and r.get("issued_seek") == seek["issued_seek"] and r["utc_ns"] >= seek["utc_ns"]]
        fresh = [r for r in frames if r["tick_hresult"] == 0 and r["pts_100ns"] >= 0]
        near = [r for r in fresh if abs(r["pts_100ns"] * 100 - target) <= TARGET_TOLERANCE_NS]
        first_transfer = next((r for r in near if r["transferred"]), None)
        previous = [r["target_ns"] for r in seeks[:i] if r["engine_id"] == seek["engine_id"]
                    and abs(r["target_ns"] - target) > 2 * TARGET_TOLERANCE_NS]
        old_transfers = [r["pts_100ns"] for r in fresh if r["transferred"] and
                         any(abs(r["pts_100ns"] * 100 - prior) <= TARGET_TOLERANCE_NS for prior in previous)]
        next_seek_ns = seeks[i + 1]["utc_ns"] if i + 1 < len(seeks) else None
        gets = [r for r in requests if r["utc_ns"] >= seek["utc_ns"] and
                (next_seek_ns is None or r["utc_ns"] < next_seek_ns)]
        observations.append(dict(
            issued_seek=seek["issued_seek"], issued_utc_ns=seek["utc_ns"], target_ns=target, hresult=seek["hresult"],
            ticks=len(frames), segment_gets_in_window=len(gets),
            first_target_tick_ms=ms(near[0]["utc_ns"] - seek["utc_ns"]) if near else None,
            first_target_transfer_ms=ms(first_transfer["utc_ns"] - seek["utc_ns"]) if first_transfer else None,
            prior_target_transfers_100ns=old_transfers,
        ))
    return observations


def fixed_followup_order(events):
    if not any(r["event"] == "fixed-seek-start" for r in events):
        return None
    mark = next((r for r in events if r["event"] in ("fixed-followup-play", "fixed-followup-seek")), None)
    if mark is None:
        return "no_followup_issued"
    play = mark["event"] == "fixed-followup-play"
    command = next((r for r in events if r["utc_ns"] >= mark["utc_ns"] and "returned_trace_sequence" in r and
                    (r["event"] == "mf-playback-command" and r["command"] == "play" if play else r["event"] == "mf-seek")), None)
    if not command:
        return "no_native_followup_recorded"
    steps = [r["step_call_sequence"] for r in events if r["event"] == "mf-frame" and
             r.get("engine_id") == command["engine_id"] and r.get("step_hresult") == 0 and r.get("step_call_sequence", 0) > 0]
    prior = [seq for seq in steps if seq < command["trace_sequence"]]
    if len(prior) != 1:
        return "step_order_ambiguous"
    if command["hresult"] != 0:
        return "native_followup_failed"
    completed = next((r for r in events if r["event"] == "mf-step-completed" and r["engine_id"] == command["engine_id"]
                      and r["trace_sequence"] > prior[0]), None)
    if not completed:
        return "no_completion_recorded"
    if any(prior[0] < seq < completed["trace_sequence"] for seq in steps):
        return "step_order_ambiguous"
    if command["returned_trace_sequence"] < completed["trace_sequence"]:
        return "followup_returned_before_completion"
    if command["trace_sequence"] < completed["trace_sequence"]:
        return "completion_during_followup"
    return "followup_started_after_completion"


def pointer_observations(events, seeks, samples, requests):
    abort = next((r for r in events if r["event"] == "pointer-abort"), None)
    pointer = [r for r in events if r["event"] == "pointer"]
    if abort:
        return dict(state="aborted", reason=abort["reason"], events=len(pointer))
    if not pointer:
        return None
    down, up = pointer[0], pointer[-1]
    if down["kind"] != "down" or up["kind"] != "up":
        return dict(state="incomplete", events=len(pointer))

    release = up["utc_ns"]
    during = [r for r in seeks if down["utc_ns"] <= r["utc_ns"] < release]
    after = [r for r in seeks if release <= r["utc_ns"]]
    native = [r for r in events if r["event"] == "mf-seek" and r["utc_ns"] >= down["utc_ns"]]
    native_held = [r for r in native if r["utc_ns"] < release]
    matches = [r["target_ns"] for r in during + after] == [r["target_ns"] for r in native]
    last = (during + after)[-1] if during or after else None
    final = next((r for r in reversed(events) if r["event"] == "mf-seek" and "issued_seek" in r and last
                  and r["utc_ns"] >= last["utc_ns"] and r["target_ns"] == last["target_ns"]), None)
    transfers = [r for r in events if final and r["utc_ns"] >= final["utc_ns"] and r["event"] == "mf-frame"
                 and r.get("issued_seek") == final["issued_seek"] and r["engine_id"] == final["engine_id"]
                 and r["transferred"] and r["pts_100ns"] >= 0]
    first = next((r for r in transfers if abs(r["pts_100ns"] * 100 - final["target_ns"]) <= TARGET_TOLERANCE_NS), None)
    clock_progress = None
    if last:
        clock_start = max(release, last["utc_ns"])
        _, progress = playback_timing([dict(last, utc_ns=clock_start)], samples, down["paused"])
        if progress is not None:
            clock_progress = round(progress + ms(clock_start - release), 2)
    video_progress = None
    if first and not down["paused"]:
        previous = first["pts_100ns"]
        origin = None
        for frame in transfers:
            if frame["utc_ns"] < max(first["utc_ns"], release):
                continue
            pts = frame["pts_100ns"]
            if origin is None or pts < previous:
                origin = pts if abs(pts * 100 - final["target_ns"]) <= TARGET_TOLERANCE_NS else None
            if origin is not None and pts - origin >= 2_500_000:  # 250 ms in 100 ns units
                video_progress = ms(frame["utc_ns"] - release)
                break
            previous = pts
    after_gets = [r for r in requests if release <= r["utc_ns"] < release + 10_000_000_000]
    keys = {(r["path"], r["range"]) for r in after_gets}
    return dict(
        state="complete", held_ms=ms(release - down["utc_ns"]), planned_ms=ms(up["planned_ns"]), moves=len(pointer) - 2,
        logical_seeks_while_held=len(during), logical_seeks_after_release=len(after), intended_target_ns=up["target_ns"],
        logical_seek_sources=Counter(r.get("source", "unlabeled") for r in during + after),
        native_seeks_while_held=len(native_held), native_seeks_after_release=len(native) - len(native_held),
        logical_and_native_targets_match=matches,
        final_target_ns=last["target_ns"] if last else None, native_final_seek_hresult=final["hresult"] if final else None,
        target_matches_released_position=last is not None and abs(last["target_ns"] - up["target_ns"]) <= TARGET_TOLERANCE_NS,
        first_final_target_pts_100ns=first["pts_100ns"] if first else None,
        release_to_first_target_transfer_ms=ms(first["utc_ns"] - release) if first else None,
        last_transferred_pts_100ns=transfers[-1]["pts_100ns"] if transfers else None,
        release_to_250ms_clock_progress_ms=clock_progress, release_to_250ms_video_progress_ms=video_progress,
        paused_throughout=down["paused"] and up["paused"] and
        all(r.get("paused") for r in samples if down["utc_ns"] <= r["utc_ns"]),
        segment_gets_after_release_10s=len(after_gets), duplicate_url_range_after_release_10s=len(after_gets) - len(keys),
    )


def segment_http_timeline(gets, responses, segments, target_ns, release, limit, poll, transfer, compare_cut_ms):
    target_index = next((i for i, (end, _) in enumerate(segments) if target_ns is not None and target_ns < end), None)
    indexes = {path: i for i, (_, path) in enumerate(segments)}

    def request_record(request):
        index = indexes.get(request["path"])
        offset = index - target_index if index is not None and target_index is not None else None
        relation = "unmapped" if offset is None else "target" if offset == 0 else "earlier" if offset < 0 else "later"
        value = request["range"]
        match = re.fullmatch(r"bytes=(\d*)-(\d*)", value)
        if not value:
            range_kind = "full"
        elif not match or not any(match.groups()):
            range_kind = "other"
        elif not match[1]:
            range_kind = "suffix"
        elif int(match[1]) == 0:
            range_kind = "zero_start"
        else:
            range_kind = "nonzero_start"
        response = responses.get(request["seq"])
        if response is None:
            outcome = "response-not-recorded"
        elif response["utc_ns"] > limit:
            outcome = "response-after-window"
        else:
            outcome = response["outcome"]
        return dict(
            started_ms=ms(request["utc_ns"] - release), relative_segment=offset, relation=relation, range_kind=range_kind,
            status=response["status"] if response and response["utc_ns"] <= limit else None,
            outcome=outcome, finished_ms=ms(response["utc_ns"] - release) if response else None,
            bytes=response["bytes"] if response and response["utc_ns"] <= limit else None,
        )

    requests = sorted(gets, key=lambda r: (r["utc_ns"], r["seq"]))
    rows = [request_record(request) for request in requests]

    def counts(group):
        return dict(gets=len(group), by_segment=Counter(r["relation"] for r in group),
                    by_range=Counter(r["range_kind"] for r in group), by_outcome=Counter(r["outcome"] for r in group),
                    by_status=Counter(r["status"] for r in group if r["status"] is not None),
                    bytes_from_recorded_responses=sum(r["bytes"] or 0 for r in group))

    def split(boundary):
        if boundary is None:
            return None
        return dict(
            boundary_ms=ms(boundary - release),
            before=counts([row for request, row in zip(requests, rows) if request["utc_ns"] < boundary]),
            at_or_after=counts([row for request, row in zip(requests, rows) if request["utc_ns"] >= boundary]),
        )

    return dict(
        first_retry=split(poll["utc_ns"] if poll else None),
        target_transfer=split(transfer["utc_ns"] if transfer else None),
        matched_clock=split(release + compare_cut_ms * 1_000_000 if compare_cut_ms is not None else None),
        requests=rows,
    )


def paused_refresh_completion(events, seek, frames, retries, gets, release):
    # Match the production cancellation condition, which is narrower than
    # the general 2 s reporting tolerance for a seek landing.
    target = seek["target_ns"] // 100
    matching = next((r for r in frames if r["transferred"] and r["tick_hresult"] == 0
                     and r["pts_100ns"] >= 0 and abs(r["pts_100ns"] - target) <= 5_000_000), None)
    if matching is None:
        return None
    # Poll and transfer can have the same UTC clock value. The UI-thread
    # emission order distinguishes the poll that actually made the transfer.
    position = next(i for i, r in enumerate(events) if r is matching)
    seek_position = next(i for i, r in enumerate(events) if r is seek)
    tail_ids = {id(r) for r in events[position+1:]}
    last_frame = max(r["utc_ns"] for r in frames)
    return dict(
        matching_transfer_ms=ms(matching["utc_ns"] - release),
        later_seek_or_play=any(r.get("engine_id") == seek["engine_id"]
                               and (r["event"] == "mf-seek" or r["event"] == "mf-playback-command" and r["command"] == "play")
                               for r in events[seek_position+1:]),
        bounded_polls_after_matching_transfer=sum(r["event"] == "mf-paused-seek-poll" and id(r) in tail_ids for r in retries),
        frame_calls_after_matching_transfer=sum(id(r) in tail_ids for r in frames),
        last_frame_ms=ms(last_frame - release),
        gets_started_after_last_frame=sum(r["utc_ns"] > last_frame for r in gets),
    )


def wake_observations(mode, events, requests, responses, segments, compare_cut_ms):
    if not mode or mode == "resume":
        return None
    release = next((r["utc_ns"] for r in events if r["event"] == "pointer" and r["kind"] == "up"), None)
    if release is None:
        return dict(mode=mode, state="no_release")
    limit = release + 24_000_000_000
    after = [r for r in events if release <= r["utc_ns"] <= limit]
    seek = next((r for r in after if r["event"] == "mf-seek" and "issued_seek" in r), None)
    frames = [r for r in after if seek and r["event"] == "mf-frame"
              and r["engine_id"] == seek["engine_id"] and r.get("issued_seek") == seek["issued_seek"]]
    ready = [r for r in frames if r["tick_hresult"] == 0
             and abs(r["pts_100ns"] * 100 - seek["target_ns"]) <= TARGET_TOLERANCE_NS]
    transferred = next((r for r in ready if r["transferred"]), None)
    retries = [r for r in after if seek and r["event"] in ("wake-retry-request", "mf-paused-seek-poll")
               and r["engine_id"] == seek["engine_id"] and r["issued_seek"] == seek["issued_seek"]]
    control = next((r for r in after if r["event"] in ("wake-f9-before-view", "wake-neutral-request")), None)
    end_f9 = next((r for r in after if r["event"] == "wake-f9-after-view"), None)

    def since_release(row):
        return ms(row["utc_ns"] - release) if row else None

    gets = [r for r in requests if release <= r["utc_ns"] <= limit]
    return dict(
        mode=mode, state="seek_observed" if seek else "no_native_seek_after_release",
        player_trace_covers_24s=any(r["utc_ns"] >= limit for r in events),
        paused_wake_armed=seek.get("paused_wake_armed") if seek else None,
        view_begins_ms=[since_release(r) for r in after if r["event"] == "wake-view-start"],
        target_polls=len(frames), last_poll_before_control_ms=since_release(next((r for r in reversed(frames)
            if control and r["utc_ns"] < control["utc_ns"]), None)),
        control_ms=since_release(control), first_ready_poll_ms=since_release(next(iter(ready), None)),
        first_transfer_ms=since_release(transferred), first_transfer_pts_100ns=transferred["pts_100ns"] if transferred else None,
        transfer_during_f9_view=bool(end_f9 and control and transferred and control["utc_ns"] <= transferred["utc_ns"] <= end_f9["utc_ns"]),
        unexpected_f9=mode != "f9" and end_f9 is not None,
        retry_requests=[dict(at_ms=since_release(r), engine_id=r["engine_id"], issued_seek=r["issued_seek"])
                        for r in after if r["event"] in ("wake-retry-request", "mf-paused-seek-poll")],
        notices=[dict(at_ms=since_release(r), notice=r["notice"], has_wake=r["has_wake"])
                 for r in after if r["event"] == "mf-notice"],
        segment_gets_after_release_24s=len(gets), duplicate_url_range_after_release_24s=len(gets)-len({(r["path"], r["range"]) for r in gets}),
        segment_http_timeline=segment_http_timeline(gets, responses, segments, seek["target_ns"] if seek else None,
                                                     release, limit, next(iter(retries), None), transferred, compare_cut_ms),
        paused_refresh_completion=paused_refresh_completion(after, seek, frames, retries, gets, release) if seek else None,
    )


def resume_observations(events, samples):
    pause = next((r for r in events if r["event"] == "mf-playback-command" and r["command"] == "pause"), None)
    if pause is None:
        return dict(state="no_native_pause")
    play = next((r for r in events if r["event"] == "mf-playback-command" and r["command"] == "play"
                 and r["engine_id"] == pause["engine_id"] and r["utc_ns"] >= pause["returned_utc_ns"]), None)
    if play is None:
        return dict(state="no_native_play", pause_hresult=pause["hresult"])
    returned = play["returned_utc_ns"]
    before = next((r.get("confirmed_position_ns") for r in reversed(samples)
                   if pause["returned_utc_ns"] <= r["utc_ns"] < play["utc_ns"] and r.get("paused")), None)
    clocks = [r for r in samples if r["utc_ns"] >= returned and r.get("confirmed_position_ns") is not None
              and r.get("playing") and not r.get("buffering")]
    frames = [r for r in events if r["event"] == "mf-frame" and r["engine_id"] == play["engine_id"]
              and r["utc_ns"] >= returned and r.get("transferred")]
    first_clock = before if before is not None else clocks[0]["confirmed_position_ns"] if clocks else None
    first_pts = frames[0]["pts_100ns"] if frames else None
    clock = next((r for r in clocks if r["confirmed_position_ns"] - first_clock >= 250_000_000), None)
    video = next((r for r in frames if r["pts_100ns"] - first_pts >= 2_500_000), None)
    return dict(
        state="play_returned", pause_hresult=pause["hresult"], play_hresult=play["hresult"],
        paused_position_ns=before, last_confirmed_position_ns=clocks[-1]["confirmed_position_ns"] if clocks else None,
        transferred_frames=len(frames), last_transferred_pts_100ns=frames[-1]["pts_100ns"] if frames else None,
        play_to_250ms_clock_progress_ms=ms(clock["utc_ns"] - returned) if clock else None,
        play_to_250ms_video_progress_ms=ms(video["utc_ns"] - returned) if video else None,
        notices=[r["notice"] for r in events if r["event"] == "mf-notice" and r["utc_ns"] >= play["utc_ns"]],
    )


def segment_ends(lines):
    end = 0
    duration = None
    segments = []
    for line in map(str.strip, lines):
        if line.startswith("#EXTINF:"):
            duration = int(Decimal(line.removeprefix("#EXTINF:").split(",", 1)[0]) * 1_000_000_000)
        elif duration is not None and line and not line.startswith("#"):
            end += duration
            segments.append((end, "/" + line.lstrip("/")))
            duration = None
    return segments


def summarize(player, http, segments=(), compare_cut_ms=None):
    wake_mode = next((r.get("wake") for r in player if r["event"] == "config"), None)
    starts = {row["trial"]: row for row in player if row["event"] == "trial-start"}
    ends = {row["trial"]: row for row in player if row["event"] in ("trial-end", "trial-interrupted")}
    responses = {row["request_id"]: row for row in http if row["event"] == "response"}
    result = []
    segment_gets = [row for row in http if row["event"] == "request"
                    and row["method"] == "GET" and row["path"].endswith(".ts")]
    for number, start in sorted(starts.items()):
        end = ends.get(number)
        begin = start["utc_ns"]
        stop = end["utc_ns"] if end else max(row["utc_ns"] for row in player)
        events = [row for row in player if begin <= row["utc_ns"] <= stop]
        samples = [row for row in events if row["event"] == "sample"]
        seeks = [row for row in events if row["event"] == "seek"]
        requests = [row for row in segment_gets if begin <= row["utc_ns"] <= stop]
        keys = Counter((row["path"], row["range"]) for row in requests)
        outcomes = Counter(responses.get(row["seq"], {}).get("outcome", "response-not-recorded")
                           for row in requests)
        confirmed, advanced = playback_timing(seeks, samples, start["paused"])
        seek_targets = [row["target_ns"] for row in seeks]
        trial = {
            "trial": number, "closed_by_marker": end is not None and end["event"] == "trial-end",
            "ready_at_start": start["ready"], "paused_at_start": start["paused"],
            "paused_at_end": end.get("paused") if end else None,
            "seek_calls": len(seeks), "segment_gets": len(requests),
            "distinct_seek_targets": len(set(seek_targets)),
            "repeated_consecutive_seek_targets": sum(a == b for a, b in zip(seek_targets, seek_targets[1:])),
            "extra_gets_same_path_and_range": sum(count - 1 for count in keys.values()),
            "http_outcomes": outcomes, "last_seek_to_confirmed_ms": confirmed,
            "last_seek_to_250ms_progress_ms": advanced,
            "seek_observations": seek_observations(seeks, samples),
            "frame_observations": frame_observations(seeks, events),
            "issued_seek_observations": issued_seek_observations(events, requests),
            "fixed_followup_order": fixed_followup_order(events),
            "pointer_observations": pointer_observations(events, seeks, samples, requests),
            "wake_observations": wake_observations(wake_mode, events, segment_gets, responses, segments, compare_cut_ms),
            "resume_observations": resume_observations(events, samples) if wake_mode == "resume" else None,
            "accepted_frame_step_calls": sum(r["event"] == "mf-frame" and r.get("step_hresult") == 0 for r in events),
            "frame_step_completion_events": sum(r["event"] == "mf-step-completed" for r in events),
            "failures": sorted({row["failure"] for row in samples if row.get("failure")}),
        }
        marker = next((r for r in events if r["event"] == "fixed-followup-play"), None)
        if marker and seeks:
            play = next((r for r in events if r["event"] == "mf-playback-command" and r["command"] == "play"
                         and r["utc_ns"] >= marker["utc_ns"] and r.get("hresult") == 0), None)
            if play:
                last_target = next((r for r in reversed(seeks) if r["utc_ns"] <= play["utc_ns"]), None)
                if last_target:
                    _, trial["play_return_to_250ms_progress_ms"] = playback_timing(
                        [dict(last_target, utc_ns=play["returned_utc_ns"])], samples, paused=False)
        if segments and seeks:
            target = seeks[-1]["target_ns"]
            path = next((path for end, path in segments if target < end), None)
            if path is not None:
                arrivals = [row for row in segment_gets if row["path"] == path]
                first = min(arrivals, key=lambda row: row["utc_ns"], default=None)
                trial.update(
                    target_segment=path,
                    target_gets_before_trial=sum(row["utc_ns"] < begin for row in arrivals),
                    target_gets_in_trial=sum(row["path"] == path for row in requests),
                    target_first_get_utc_ns=first["utc_ns"] if first else None,
                    target_first_get_range=first["range"] if first else None,
                    target_first_get_after_f8=first is not None and begin < first["utc_ns"] <= stop,
                )
        result.append(trial)
    return result


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("player", type=Path)
    parser.add_argument("http", type=Path)
    parser.add_argument("--playlist", type=Path, help="local media playlist for the final seek target's segment")
    parser.add_argument("--compare-cut-ms", type=int, help="also split segment GETs at this time after release in all arms")
    args = parser.parse_args()
    if args.compare_cut_ms is not None and not 0 <= args.compare_cut_ms <= 24_000:
        parser.error("--compare-cut-ms must be in 0..24000")
    http = read_rows(args.http)
    player = read_rows(args.player)
    segments = segment_ends(args.playlist.read_text(encoding="utf-8-sig").splitlines()) if args.playlist else ()
    print(json.dumps({"http_config": next((r for r in http if r["event"] == "config"), None),
                      "player_config": next((r for r in player if r["event"] == "config"), None),
                      "startup": next((r for r in player if r["event"] == "startup-result"), None),
                      "native_failure": next((r for r in player if r["event"] == "native-stream-failure"), None),
                      "trials": summarize(player, http, segments, args.compare_cut_ms)}, ensure_ascii=False, indent=2))
