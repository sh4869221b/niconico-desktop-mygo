"""Locate fixed synthetic presentation slots at Media Foundation application boundaries."""

import argparse
from bisect import bisect_left
from collections import Counter, defaultdict
from fractions import Fraction
import json
from pathlib import Path
from statistics import median_low
import subprocess

from analyze_output import GAP_MS, HOLD_LIMIT_MS, SCHEMA, assess, identify_fixture, manifest_for_fps, require, uint, verify_geometry
from fixture_frames import presentation_timestamps, read_markers
from make_fixture import DURATION, FPS, hold_frames
from mf_stage_clock import observations
from verify_pair import is_digest, mapping, positive_int, read_json


REFERENCE = "mygo-hls-marker-pts-reference-v1"
ID_COUNT = DURATION * FPS
# One fixed offset must reconcile real paired texture markers with MF PTS.
# This is a media-time identification tolerance of 100 us, not a QPC gate.
PTS_TOLERANCE = 1000
ANCHORS_PER_SIDE = 8
TICK_LIMIT = 8192
READ_OUTCOMES = ("decoded", "unreadable", "map-failed", "map-invalid", "not-drained")
LOCAL_READ_FAILURES = ("marker-map-failed", "marker-map-invalid", "marker-unreadable", "marker-readback-not-drained",
                       "marker-staging-full", "marker-staging-create-failed", "marker-outside-dirty-scissors")


def markers_for_slots(fps, hold):
    treatment = hold_frames(fps)
    return [treatment["replacement"] if hold and treatment["first"] <= i <= treatment["last"] else i
            for i in range(DURATION * fps)]


def make_reference(root, receipt, fps=FPS, hold=False):
    playlist = root / "high/index.m3u8"
    timestamps = presentation_timestamps(playlist, fps, DURATION)
    markers = read_markers(playlist, DURATION * fps)
    require(markers == markers_for_slots(fps, hold), "reference marker IDs diverge from presentation order")
    return {"schema": REFERENCE, "fixture_receipt_sha256": receipt, "validated_marker_count": len(markers),
            "relative_pts_100ns": [round((t - timestamps[0]) * 10_000_000) for t in timestamps],
            "fixture_fps": fps, "video_hold": hold, "slot_marker_ids": markers}


def reference_pts(reference, receipt, fps, hold, markers):
    require(reference.get("schema") == REFERENCE and reference.get("fixture_receipt_sha256") == receipt and
            reference.get("validated_marker_count") == len(markers), "reference identity or coverage unverified")
    if fps != FPS or hold or any(key in reference for key in ("fixture_fps", "video_hold", "slot_marker_ids")):
        require(type(reference.get("fixture_fps")) is int and reference["fixture_fps"] == fps and
                reference.get("video_hold") is hold and reference.get("slot_marker_ids") == markers,
                "reference does not prove slot-to-marker mapping for this fixture")
    pts = reference.get("relative_pts_100ns")
    require(isinstance(pts, list) and len(pts) == len(markers) and
            all(uint(t) and t == round(Fraction(i * 10_000_000, fps)) for i, t in enumerate(pts)),
            "invalid reference PTS table")
    return pts


def ticks_and_generations(trace):
    mf = mapping(trace.get("mf_stages"))
    closed = mf.get("closed_qpc")
    ticks = mf.get("ticks")
    require(positive_int(closed) and mf.get("failure") in (None, "") and
            isinstance(ticks, list) and 1 <= len(ticks) <= TICK_LIMIT and all(isinstance(row, dict) for row in ticks),
            "MF tick ledger not closed or complete")
    generations = {}
    previous = 0
    for seq, row in enumerate(ticks, 1):
        q, status, pts = (row.get(k) for k in ("tick_return_qpc", "tick_hresult", "pts_100ns"))
        require(type(row.get("seq")) is int and row["seq"] == seq and positive_int(q) and previous <= q <= closed and
                uint(status) and status <= 0xffffffff and type(pts) is int and (status == 0 or pts == 0) and
                type(row.get("startup", False)) is bool, "invalid MF tick sequence, status or QPC")
        stage, copied, selected, referenced, gen = (row.get(k, 0) for k in
            ("transfer", "transfer_return_qpc", "selected_qpc", "renderer_ref_qpc", "generation"))
        require(all(uint(x) for x in (copied, selected, referenced, gen)), "invalid MF generation evidence")
        require((not stage and copied == gen == selected == referenced == 0) or
                (stage in ("copied", "copy-unconfirmed", "native-size-unavailable", "texture-allocation-failed", "texture-acquire-failed")
                 and status == 0 and q <= copied <= closed), "unpaired MF transfer")
        hrs = [row.get(k, 0) for k in ("acquire_hresult", "copy_hresult", "release_hresult")]
        require(all(uint(hr) and hr <= 0xffffffff for hr in hrs), "invalid transfer HRESULT")
        if stage == "copied":
            require(gen == len(generations) + 1 and hrs == [0, 0, 0] and
                    (selected == referenced == 0 or copied <= selected <= closed and (referenced == 0 or selected <= referenced <= closed)),
                    "missing, reused or unordered MF generation")
            generations[gen] = row
        else:
            require(gen == selected == referenced == 0, "unconfirmed transfer gained an image generation")
        if copied and seq < len(ticks):
            require(max(copied, selected) <= ticks[seq].get("tick_return_qpc", -1),
                    "transfer or bitmap selection crossed MF poll boundary")
        previous = q
    return ticks, generations


def draw_rows(trace, generations, fps):
    rows = trace.get("rows")
    require(isinstance(rows, list) and 1 <= len(rows) <= TICK_LIMIT and all(isinstance(row, dict) for row in rows),
            "draw ledger unverified")
    by_generation, paired = defaultdict(list), {}
    previous = 0
    for seq, row in enumerate(rows, 1):
        q, gen, ref, attempts, hr = (row.get(k, 0) for k in ("draw_qpc", "mf_generation", "video_ref", "attempts", "hresult"))
        require(type(row.get("seq")) is int and row["seq"] == seq and positive_int(q) and previous <= q and
                uint(gen) and uint(ref) and ref <= seq and uint(hr) and hr <= 0xffffffff and
                type(attempts) is int and attempts in (0, 1), "invalid or retried draw/Present record")
        enter, finish = (row.get(k, 0) for k in ("present_enter_qpc", "present_return_qpc"))
        require(all(uint(x) for x in (enter, finish)) and
                ((attempts == 0 and enter == finish == hr == 0) or (attempts == 1 and q <= enter <= finish)),
                "unpaired Present QPC")
        previous = max(q, finish)
        if gen == 0:
            require(ref == 0 and "marker" not in row and not row.get("marker_read"), "draw without MF provenance")
            continue
        transfer = generations.get(gen)
        require(transfer and positive_int(transfer.get("renderer_ref_qpc")) and transfer["renderer_ref_qpc"] <= q,
                "draw generation has no selected renderer reference")
        by_generation[gen].append(row)
        outcome, read_q = row.get("marker_read", ""), row.get("marker_read_qpc", 0)
        marker, marker_pts = row.get("marker"), row.get("marker_source_pts_ns")
        if outcome == "copy-not-queued":
            # A retry may later sample the same texture, but this row has no pixels.
            require(read_q == 0 and marker is None and marker_pts is None, "unpaired marker-copy failure")
        elif ref == seq:
            require(outcome in READ_OUTCOMES and positive_int(read_q) and q <= read_q, "marker result missing")
            if outcome == "decoded":
                require(uint(marker) and marker < DURATION * fps and
                        type(marker_pts) is int and marker_pts == marker * 10**9 // fps, "unverified paired marker")
                require(gen not in paired, "generation sampled twice")
                paired[gen] = marker
            else:
                require(marker is None and marker_pts is None, "unreadable marker has a value")
        else:
            require(ref > 0 and rows[ref-1].get("mf_generation") == gen and
                    rows[ref-1].get("video_ref") == ref and outcome == "" and read_q == 0 and
                    marker is None and marker_pts is None, "redraw references a different MF generation")
    return by_generation, paired


def anchor(ticks, generations, paired, pts, interval, markers, ambiguous_marker, fps):
    first, last = interval
    candidates = [(i, generations[g]["pts_100ns"] - pts[i], generations[g]["tick_return_qpc"])
                  for g, i in paired.items() if i != ambiguous_marker and not generations[g].get("startup", False)]
    left = [row for row in candidates if first - 6 * fps <= row[0] < first]
    right = [row for row in candidates if last < row[0] <= last + 6 * fps]
    require(len({r[0] for r in left}) >= ANCHORS_PER_SIDE and len({r[0] for r in right}) >= ANCHORS_PER_SIDE,
            "insufficient independent PTS/marker anchors surrounding interval")
    offset = median_low([row[1] for row in left + right])
    lo, hi = min(r[2] for r in left), max(r[2] for r in right)
    require(all(abs(delta - offset) <= PTS_TOLERANCE for _, delta, q in candidates if lo <= q <= hi),
            "MF PTS and encoded marker disagree with a fixed origin")
    ordered, last_id = {}, -1
    bracket = [row for row in ticks if lo <= row["tick_return_qpc"] <= hi]
    for row in bracket:
        hr = row["tick_hresult"]
        require(hr in (0, 1) and not row.get("startup", False), "unsupported MF poll status inside PTS bracket")
        if hr == 1:
            continue
        relative = row["pts_100ns"] - offset
        n = bisect_left(pts, relative)
        match = min((i for i in (n - 1, n) if 0 <= i < len(pts)), key=lambda i: abs(pts[i] - relative))
        require(abs(pts[match] - relative) <= PTS_TOLERANCE and match > last_id,
                "unmapped, repeated or reversed MF PTS inside bracket")
        last_id = match
        gen = row.get("generation", 0)
        require(gen not in paired or paired[gen] == markers[match], "generation marker disagrees with mapped MF PTS")
        ordered[match] = row
    require(min(ordered) < first and max(ordered) > last, "MF tick bracket does not cover measurement interval")
    return bracket, ordered, (len(left), len(right))


def locus(tick, draws, marker):
    if not tick:
        return "not-returned-by-polled-mf-tick"
    if not tick.get("generation"):
        return "tick-without-proven-transfer"
    if not tick.get("selected_qpc"):
        return "transfer-generation-not-selected"
    if not draws:
        if tick.get("renderer_ref_qpc"):
            return "renderer-referenced-without-recorded-draw"
        return "selected-generation-without-recorded-draw"
    if not any(row["attempts"] == 1 and row["hresult"] == 0 for row in draws):
        return "draw-without-s-ok-present"
    if marker is None:
        return "s-ok-submission-without-readable-marker"
    return "observed-at-app-output"


def verified_boundaries(trace, reference, receipt, interval, fps=FPS, hold=False):
    require(trace.get("schema") == SCHEMA and trace.get("backend") == "mf" and
            trace.get("fixture_receipt_sha256") == receipt and is_digest(trace.get("exe_sha256")),
            "MF synthetic trace identity unverified")
    rate = trace.get("fixture_fps", FPS)
    require(type(rate) is int and rate == fps and (fps == 30 or fps == FPS and not hold), "wrong MF fixture cadence or treatment")
    hz = trace.get("qpc_hz")
    require(positive_int(hz) and type(trace.get("end_qpc_hz")) is int and
            hz == trace["end_qpc_hz"] and hz <= 10**10, "invalid trace clock")
    require(trace.get("renderer_bound") is True and trace.get("renderer_closed") is True and
            trace.get("failure") in (None, "", *LOCAL_READ_FAILURES), "renderer scope or continuity unverified")
    failures = mapping(trace.get("geometry_failures"))
    require(set(failures) <= {"marker-outside-dirty-scissors"}, "renderer geometry failed outside a marker copy")
    verify_geometry(trace)
    markers = markers_for_slots(fps, hold)
    pts = reference_pts(reference, receipt, fps, hold, markers)
    ticks, generations = ticks_and_generations(trace)
    by_generation, paired = draw_rows(trace, generations, fps)
    ambiguous_marker = hold_frames(fps)["replacement"] if hold else None
    bracket, matched, anchors = anchor(ticks, generations, paired, pts, interval, markers, ambiguous_marker, fps)
    return hz, pts, by_generation, paired, bracket, matched, anchors


def hold_observations(treatment, matched, by_generation, rows, hz):
    first, last, marker = (treatment[key] for key in ("first", "last", "replacement"))
    result = {"programmed_slots_inclusive": [first, last], "held_marker": marker,
              "repeat_slots_returned": [slot for slot in range(first, last + 1) if slot in matched],
              "marker_boundary": {"status": "unknown"}}
    # Use the first confirmed occurrence of the held content, matching the
    # original output metric. Its presentation slot can be a repeated slot.
    endpoints = []
    for slots, content in ((range(marker, last + 1), marker), ([last + 1], last + 1)):
        candidates = [(slot, row) for slot in slots
                      for row in by_generation.get(matched.get(slot, {}).get("generation"), ())
                      if row.get("marker") == content and row["attempts"] == 1 and row["hresult"] == 0]
        if not candidates:
            return result
        endpoints.append(min(candidates, key=lambda pair: pair[1]["seq"]))
    (slot_a, row_a), (slot_b, row_b) = endpoints
    present_a, present_b = row_a["present_return_qpc"], row_b["present_return_qpc"]
    if present_a < present_b:
        between = rows[row_a["seq"]:row_b["seq"]-1]
        if any(row["attempts"] != 1 or row["hresult"] != 0 or row.get("marker") not in (None, marker) or
               row.get("marker_read", "") not in ("", "decoded") for row in between):
            return result
        gap = (present_b - present_a) * 1000 / hz
        result["marker_boundary"] = {"status": "measured", "from": marker, "to": last + 1,
                                     "presentation_slots": [slot_a, slot_b], "present_return_ms": gap,
                                     "inside_timing_band": GAP_MS <= gap <= HOLD_LIMIT_MS}
    return result


def neighboring_polls(missing, matched, bracket, hz):
    ordered = list(matched)
    first_seq = bracket[0]["seq"]
    nearest = {}
    for slot in missing:
        i = bisect_left(ordered, slot)
        left, right = ordered[i-1], ordered[i]
        lo, hi = matched[left]["seq"], matched[right]["seq"]
        polls = bracket[lo-first_seq:hi-first_seq+1]
        worst = max(b["tick_return_qpc"] - a["tick_return_qpc"] for a, b in zip(polls, polls[1:]))
        nearest[slot] = {"returned_slots_before_after": [left, right], "poll_seq_before_after": [lo, hi],
                         "max_adjacent_poll_gap_ms": worst * 1000 / hz,
                         "intervening_s_false": sum(row["tick_hresult"] == 1 for row in polls[1:-1])}
    return nearest


def analyze(trace, reference, receipt, interval, fps=FPS, hold=False):
    hz, _, by_generation, paired, bracket, matched, anchors = verified_boundaries(trace, reference, receipt, interval, fps, hold)
    treatment = hold_frames(fps)
    totals, missing, detail = Counter(), defaultdict(list), Counter()
    first, last = interval
    for i in range(first, last + 1):
        if hold and treatment["first"] <= i <= treatment["last"]:
            continue
        tick = matched.get(i, {})
        gen = tick.get("generation", 0)
        draws = by_generation[gen]
        stage = locus(tick, draws, paired.get(gen))
        totals[stage] += 1
        if stage != "observed-at-app-output":
            missing[stage].append(i)
            for label in [tick.get("transfer")] + [row.get("marker_read") for row in draws]:
                if label:
                    detail[label] += 1
    max_poll_gap = max(b["tick_return_qpc"] - a["tick_return_qpc"] for a, b in zip(bracket, bracket[1:]))
    decision = assess(trace, receipt, interval, hold, fps)
    result = {
        "status": "attributed-at-application-boundaries", "interval_ids_inclusive": list(interval),
        "app_output_admission": decision["status"], "app_output_control": decision.get("control", "unknown"),
        "counts": dict(totals), "missing_ids_by_first_unproven_boundary": dict(missing),
        "missing_id_transfer_and_marker_events": dict(detail),
        "pts_anchors_before_after": list(anchors),
        "bracket_tick_s_ok": sum(row["tick_hresult"] == 0 for row in bracket),
        "bracket_tick_s_false": sum(row["tick_hresult"] == 1 for row in bracket),
        "bracket_max_poll_gap_ms": max_poll_gap * 1000 / hz,
    }
    if fps == 30:
        result.update(fixture_fps=fps, treatment="hold" if hold else "normal",
                      not_returned_poll_context=neighboring_polls(missing.get("not-returned-by-polled-mf-tick", ()), matched, bracket, hz),
                      media_clock=observations(trace["mf_stages"], bracket, matched, sorted(i for ids in missing.values() for i in ids), hz))
    if hold:
        result["intentional_hold"] = hold_observations(treatment, matched, by_generation, trace["rows"], hz)
    return result


def review(trace, reference, receipt, interval, fps=FPS, hold=False):
    try:
        return analyze(mapping(trace), mapping(reference), receipt, interval, fps, hold)
    except (KeyError, TypeError, ValueError, OverflowError) as e:
        return {"status": "unknown", "reason": str(e), "app_output_admission": "unknown"}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--fixture", required=True, type=Path)
    parser.add_argument("--fps", type=int, choices=(30, FPS), default=FPS)
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--write-reference", type=Path)
    mode.add_argument("--trace", type=Path)
    parser.add_argument("--reference", type=Path)
    args = parser.parse_args()
    manifest = manifest_for_fps(read_json(Path(__file__).with_name("pair.json")), args.fps)
    try:
        receipt, hold = identify_fixture(args.fixture, manifest)
        require(not hold or args.fps == 30, "held fixture attribution requires 30 fps")
        if args.write_reference:
            reference = make_reference(args.fixture, receipt, args.fps, hold)
            with args.write_reference.open("x", encoding="utf-8") as out:
                json.dump(reference, out, indent=2)
            result = {"status": "verified-reference", "fixture_receipt_sha256": receipt, "frame_count": DURATION * args.fps}
        else:
            require(args.reference is not None, "--reference is required with --trace")
            result = review(read_json(args.trace), read_json(args.reference), receipt,
                            manifest["fixture"]["content_frame_ids_inclusive"], args.fps, hold)
    except (OSError, KeyError, TypeError, ValueError, subprocess.SubprocessError) as e:
        result = {"status": "unknown", "reason": str(e), "app_output_admission": "unknown"}
    print(json.dumps(result, indent=2))
    return 2 if result["status"] == "unknown" else 0


if __name__ == "__main__":
    raise SystemExit(main())
