"""Reconcile sanitized ledgers for one synthetic self-window WGC trial."""

import argparse
import json
from pathlib import Path
import sys

from review_wgc_preflight import clock_problem
from verify_pair import mapping, positive_int, read_json


SCHEMA = "synthetic-own-window-wgc-boundaries-v1"
DXGI_STATUS_OCCLUDED = 0x087A0001


def nonnegative_int(value):
    return type(value) is int and value >= 0


def producer_frames(rows, planned):
    if not isinstance(rows, list):
        raise ValueError("producer-ledger-missing")
    frames = {}
    last_marker = -1
    last_generation = 0
    for row in rows:
        row = mapping(row)
        marker = row.get("id")
        generated = row.get("generated_qpc")
        submitted = row.get("draw_submitted_qpc")
        gpu_done = row.get("gpu_done_observed_qpc")
        attempts = row.get("present")
        if (type(marker) is not int or marker not in planned or
                marker <= last_marker or not positive_int(generated) or
                generated < last_generation or not isinstance(attempts, list)):
            raise ValueError("producer-generation-record-invalid")
        if submitted is not None and (not positive_int(submitted) or submitted < generated):
            raise ValueError("producer-draw-record-invalid")
        if gpu_done is not None and (submitted is None or not positive_int(gpu_done) or gpu_done < submitted):
            raise ValueError("gpu-event-observation-invalid")
        last_return = submitted
        for attempt in attempts:
            attempt = mapping(attempt)
            enter, leave, hresult = (attempt.get(k) for k in ("enter_qpc", "return_qpc", "hresult"))
            if (last_return is None or not positive_int(enter) or not positive_int(leave) or
                    not last_return <= enter <= leave or not nonnegative_int(hresult) or hresult > 0xFFFFFFFF):
                raise ValueError("present-attempt-record-invalid")
            last_return = leave
        frames[marker] = row
        last_marker, last_generation = marker, generated
    return frames


def capture_frames(rows, frames, limits, frequency):
    if not isinstance(rows, list) or not rows:
        raise ValueError("capture-ledger-missing")
    observed = set()
    unreadable = set()
    unassigned = 0
    work_before_release = 0
    last_source = 0
    last_acquired = 0
    for seq, row in enumerate(rows, start=1):
        row = mapping(row)
        if type(row.get("seq")) is not int or row["seq"] != seq:
            raise ValueError("acquisition-sequence-gap")
        source, acquired, released = (row.get(k) for k in ("frame_qpc", "acquired_qpc", "released_qpc"))
        callback, readback, decode = (row.get(k) for k in ("callback_qpc", "readback_started_qpc", "decode_started_qpc"))
        if (not all(positive_int(x) for x in (source, acquired, released)) or
                source < last_source or not last_acquired <= acquired <= released or
                (callback is not None and (not positive_int(callback) or callback > acquired))):
            raise ValueError("acquisition-clock-order-invalid")
        for reception in (acquired, callback):
            if reception is not None and (
                    (source - reception) * 1_000_000 > frequency * limits["wgc_future_lead_max_us"] or
                    (reception - source) * 1_000_000 > frequency * limits["wgc_stale_age_max_us"]):
                raise ValueError("acquisition-clock-outside-limits")
        if ((readback is not None and (not positive_int(readback) or readback < acquired)) or
                (decode is not None and (readback is None or not positive_int(decode) or decode < readback))):
            raise ValueError("readback-or-decode-clock-order-invalid")
        if any(start is not None and start < released for start in (readback, decode)):
            work_before_release += 1

        outcome = row.get("outcome")
        marker = row.get("marker_id")
        secondary = row.get("independent_marker_id")
        if outcome not in ("decoded", "unreadable", "readback-dropped", "no-content-marker"):
            raise ValueError("acquisition-outcome-invalid")
        if ((marker is not None and (outcome != "decoded" or type(marker) is not int)) or
                (secondary is not None and (outcome not in ("unreadable", "decoded") or type(secondary) is not int)) or
                (outcome == "decoded" and (marker is None or secondary not in (None, marker))) or
                (outcome in ("decoded", "unreadable", "no-content-marker") and decode is None) or
                (outcome == "readback-dropped" and decode is not None)):
            raise ValueError("capture-marker-attribution-invalid")
        identity = marker if outcome == "decoded" else secondary
        if identity is not None:
            published = frames.get(identity)
            if published is None or published.get("draw_submitted_qpc") is None or published["draw_submitted_qpc"] > source:
                raise ValueError("capture-marker-without-prior-draw-evidence")
            (observed if outcome == "decoded" else unreadable).add(identity)
        elif outcome in ("unreadable", "readback-dropped"):
            unassigned += 1
        last_source, last_acquired = source, acquired
    return observed, unreadable, unassigned, work_before_release


def missing_marker(marker, frame, unreadable):
    present_codes = [a["hresult"] for a in frame["present"]] if frame else []
    accepted = 0 in present_codes
    if marker in unreadable:
        reason = "acquired-marker-primary-unreadable"
    elif frame is None:
        reason = "no-generation-in-closed-ledger"
    elif frame.get("draw_submitted_qpc") is None:
        reason = "generated-no-draw-submission"
    elif not accepted:
        reason = "draw-submitted-no-s-ok-present"
    else:
        reason = "present-s-ok-wgc-marker-unseen"
    return {
        "id": marker,
        "evidence": reason,
        "gpu_completion_observed": bool(frame and frame.get("gpu_done_observed_qpc") is not None),
        "present_s_ok": accepted,
        "present_attempts": len(present_codes),
        "present_occluded_attempts": present_codes.count(DXGI_STATUS_OCCLUDED),
        "localized": reason != "present-s-ok-wgc-marker-unseen",
    }


def review(report, limits):
    result = {"ledger": "unknown", "video_timing": "unknown", "missing_markers": []}
    scope = mapping(report.get("scope"))
    if report.get("schema") != SCHEMA or any(scope.get(k) is not True for k in (
            "own_synthetic_window_only", "same_run_window_and_fixture_verified", "planned_ids_verified",
            "producer_closed_no_record_loss", "capture_closed_and_drained_no_record_loss",
            "stage_and_same_acquisition_marker_provenance_verified")):
        return {**result, "reason": "scope-identity-or-ledger-completeness-unverified"}
    clock = mapping(report.get("normalized_clock"))
    problem = clock_problem(clock, report.get("observer_qpc_frequency_hz"), limits)
    if problem:
        return {**result, "reason": problem}
    frequency = clock["qpc_frequency_hz"]
    app_frequency = report.get("producer_qpc_frequency_hz")
    if not positive_int(app_frequency) or app_frequency != frequency:
        return {**result, "reason": "producer-qpc-frequency-mismatch"}

    planned = report.get("planned_ids")
    if (not isinstance(planned, list) or not planned or not all(nonnegative_int(m) for m in planned) or
            any(b != a + 1 for a, b in zip(planned, planned[1:]))):
        return {**result, "reason": "planned-marker-ids-invalid"}
    try:
        frames = producer_frames(report.get("producer"), set(planned))
        observed, unreadable, unassigned, early_work = capture_frames(report.get("acquisitions"), frames, limits, frequency)
    except ValueError as exc:
        return {**result, "reason": str(exc)}
    return {
        **result,
        "ledger": "reviewed",
        "planned_count": len(planned),
        "observed_count": len(observed),
        "unassigned_readback_or_decode_failures": unassigned,
        "acquisitions_with_readback_or_decode_started_before_release": early_work,
        "missing_markers": [missing_marker(m, frames.get(m), unreadable) for m in planned if m not in observed],
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("report", help="local sanitized boundary ledger, or - for stdin")
    args = parser.parse_args()
    limits = read_json(Path(__file__).with_name("pair.json"))["admission"]
    try:
        data = json.load(sys.stdin) if args.report == "-" else read_json(Path(args.report))
        result = review(mapping(data), limits)
    except (OSError, ValueError):
        result = {"ledger": "unknown", "video_timing": "unknown", "missing_markers": [],
                  "reason": "report-unreadable"}
    print(json.dumps(result, indent=2))
    return 0 if result["ledger"] == "reviewed" else 2


if __name__ == "__main__":
    raise SystemExit(main())
