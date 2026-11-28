"""Summarize marked local HLS trials using Windows player and server JSONL."""
import argparse
from collections import Counter
from decimal import Decimal
import json
from pathlib import Path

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


def summarize(player, http, segments=()):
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
            "seek_calls": len(seeks), "segment_gets": len(requests),
            "distinct_seek_targets": len(set(seek_targets)),
            "repeated_consecutive_seek_targets": sum(a == b for a, b in zip(seek_targets, seek_targets[1:])),
            "extra_gets_same_path_and_range": sum(count - 1 for count in keys.values()),
            "http_outcomes": outcomes, "last_seek_to_confirmed_ms": confirmed,
            "last_seek_to_250ms_progress_ms": advanced,
            "seek_observations": seek_observations(seeks, samples),
            "frame_observations": frame_observations(seeks, events),
            "failures": sorted({row["failure"] for row in samples if row.get("failure")}),
        }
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
    args = parser.parse_args()
    http = read_rows(args.http)
    player = read_rows(args.player)
    segments = segment_ends(args.playlist.read_text(encoding="utf-8-sig").splitlines()) if args.playlist else ()
    print(json.dumps({"http_config": next((r for r in http if r["event"] == "config"), None),
                      "player_config": next((r for r in player if r["event"] == "config"), None),
                      "startup": next((r for r in player if r["event"] == "startup-result"), None),
                      "native_failure": next((r for r in player if r["event"] == "native-stream-failure"), None),
                      "trials": summarize(player, http, segments)}, ensure_ascii=False, indent=2))
