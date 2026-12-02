"""Review missing 60 fps MF IDs and optional independently anchored poll times."""

import argparse
from bisect import bisect_left
import json
from pathlib import Path

from analyze_output import identify_fixture, require
from attribute_mf import verified_boundaries
from verify_pair import digest, is_digest, mapping, positive_int, read_json


CLOCK_SCHEMA = "mygo-mf-independent-poll-clock-v1"


def playback_bounds(clock, trace_sha, epoch_evidence_sha, hz, receipt, polls):
    """Validate optional evidence; never derive playback time from frame PTS."""
    require(clock.get("schema") == CLOCK_SCHEMA and clock.get("trace_sha256") == trace_sha and is_digest(trace_sha) and
            clock.get("fixture_receipt_sha256") == receipt and clock.get("qpc_hz") == hz and
            clock.get("source") == "IMFMediaEngine.GetCurrentTime" and
            clock.get("normalized_origin") == "first-fixture-video-pts" and is_digest(epoch_evidence_sha) and
            clock.get("epoch_evidence_sha256") == epoch_evidence_sha and
            clock.get("continuity") == "playing-1x-without-seek", "independent media clock identity or epoch unverified")
    # Error bound must include the independent reading's precision and its
    # conversion into the reference fixture's media origin.
    error = clock.get("position_error_100ns")
    require(type(error) is int and 0 <= error <= 10000, "independent position error unverified")
    samples = clock.get("poll_samples")
    require(isinstance(samples, list) and 1 <= len(samples) <= 8192, "missing independent poll samples")
    stamps = {row["seq"]: row["tick_return_qpc"] for row in polls}
    bounds = {}
    last_seq = last_read = last_position = last_read_start = 0
    for sample in samples:
        sample = mapping(sample)
        seq = sample.get("seq")
        stamp = sample.get("tick_return_qpc")
        q = [sample.get(k) for k in ("before_read_enter_qpc", "before_read_return_qpc",
                                     "after_read_enter_qpc", "after_read_return_qpc")]
        before, after = (sample.get(k) for k in ("before_position_100ns", "after_position_100ns"))
        require(positive_int(seq) and seq > last_seq and positive_int(stamp) and stamps.get(seq) == stamp and
                all(positive_int(v) for v in q) and last_read <= q[0] <= q[1] <= stamp <= q[2] <= q[3] and
                (q[3] - q[0]) * 1000 <= hz and
                type(before) is int and type(after) is int and last_position <= before <= after <= 30 * 10_000_000 and
                (after - before - 2 * error) * hz <= (q[3] - q[0]) * 10_000_000,
                "invalid or non-monotone playback-clock bracket")
        if last_seq:
            delta = before - last_position
            require((delta + 2 * error) * hz >= (q[0] - last_read) * 10_000_000 and
                    (delta - 2 * error) * hz <= (q[1] - last_read_start) * 10_000_000,
                    "playback clock does not agree with measured 1x QPC bounds")
        bounds[seq] = (before - error, after + error)
        last_seq, last_read, last_position, last_read_start = seq, q[3], after, q[2]
    return bounds


def locate(pts, seqs, bounds):
    if not bounds or any(seq not in bounds for seq in seqs):
        return {"expected_pts_vs_polls": "unknown"}
    if pts < bounds[seqs[0]][0] or pts > bounds[seqs[-1]][1]:
        return {"expected_pts_vs_polls": "outside_surrounding_returned_frame_polls"}
    for a, b in zip(seqs, seqs[1:]):
        if bounds[a][1] < pts < bounds[b][0]:
            return {"expected_pts_vs_polls": "strictly_between_adjacent_poll_returns", "adjacent_poll_seq": [a, b]}
    return {"expected_pts_vs_polls": "overlaps_poll_clock_bound"}


def review(trace, reference, receipt, interval, trace_sha=None, clock=None, epoch_evidence_sha=None):
    try:
        hz, pts, _, _, polls, matched, _ = verified_boundaries(trace, reference, receipt, interval)
        bounds, clock_problem = None, "trace has no independent playback-clock brackets"
        if clock is not None:
            try:
                # Include original startup or out-of-bracket polls for
                # identity checking when samples span a full recording.
                bounds = playback_bounds(mapping(clock), trace_sha, epoch_evidence_sha, hz, receipt, trace["mf_stages"]["ticks"])
                clock_problem = None
            except (ValueError, TypeError) as e:
                clock_problem = str(e)
        ordered = list(matched)
        by_seq = {row["seq"]: row for row in polls}
        missing = []
        for marker in range(interval[0], interval[1] + 1):
            if marker in matched:
                continue
            i = bisect_left(ordered, marker)
            earlier, later = ordered[i-1], ordered[i]
            lo, hi = matched[earlier]["seq"], matched[later]["seq"]
            seqs = list(range(lo, hi + 1))
            gaps = [by_seq[b]["tick_return_qpc"] - by_seq[a]["tick_return_qpc"] for a, b in zip(seqs, seqs[1:])]
            missing.append({
                "fixture_id": marker, "fixture_expected_pts_100ns": pts[marker],
                "surrounding_returned_frame_ids": [earlier, later], "surrounding_poll_seq": [lo, hi],
                "return_span_ms": sum(gaps) * 1000 / hz, "max_adjacent_poll_gap_ms": max(gaps) * 1000 / hz,
                "intervening_s_false_count": sum(by_seq[seq]["tick_hresult"] == 1 for seq in seqs[1:-1]),
                **locate(pts[marker], seqs, bounds),
            })
        return {"status": "reviewed-poll-intervals", "clock_qpc_status": "verified-brackets" if bounds else "unknown",
                "clock_reason": clock_problem, "not_returned_count": len(missing), "missing": missing}
    except (ValueError, TypeError, KeyError, ArithmeticError) as e:
        return {"status": "unknown", "reason": str(e)}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--fixture", required=True, type=Path)
    parser.add_argument("--reference", required=True, type=Path)
    parser.add_argument("--trace", required=True, type=Path)
    parser.add_argument("--clock", type=Path, help="optional independent playback-clock bounds collected separately")
    parser.add_argument("--epoch-evidence", type=Path, help="local evidence for the independently verified normalized clock origin")
    args = parser.parse_args()
    try:
        manifest = read_json(Path(__file__).with_name("pair.json"))
        receipt, hold = identify_fixture(args.fixture, manifest)
        require(not hold, "poll phase review requires the existing unheld 60 fps fixture")
        result = review(mapping(read_json(args.trace)), mapping(read_json(args.reference)), receipt,
                        manifest["fixture"]["content_frame_ids_inclusive"], digest(args.trace),
                        read_json(args.clock) if args.clock else None,
                        digest(args.epoch_evidence) if args.epoch_evidence else None)
    except (OSError, ValueError, TypeError, KeyError) as e:
        result = {"status": "unknown", "reason": str(e)}
    print(json.dumps(result, indent=2))
    return 2 if result["status"] == "unknown" else 0


if __name__ == "__main__":
    raise SystemExit(main())
