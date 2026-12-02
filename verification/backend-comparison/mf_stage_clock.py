"""Validate the optional, post-transfer MF playback-position samples."""

from bisect import bisect_left

from analyze_output import percentile95, require, uint


def observations(ledger, bracket, matched, missing_ids, hz):
    clock = ledger.get("media_clock")
    if "media_clock" not in ledger:
        return {"status": "disabled"}
    try:
        require(isinstance(clock, dict) and clock.get("failure") in (None, ""), "native clock recording failed")
        samples = clock.get("samples")
        ticks = ledger["ticks"]
        steady = [row for row in ticks if not row.get("startup", False)]
        require(isinstance(samples, list) and len(samples) == len(steady) and samples, "missing steady poll clock reads")
        by_seq = {}
        for row, sample in zip(steady, samples):
            seq = row["seq"]
            require(isinstance(sample, dict) and type(sample.get("seq")) is int and sample["seq"] == seq,
                    "post-transfer clock read did not match its poll")
            enter, returned = sample.get("enter_qpc"), sample.get("return_qpc")
            next_qpc = ticks[seq]["tick_return_qpc"] if seq < len(ticks) else ledger["closed_qpc"]
            require(uint(enter) and uint(returned) and max(row["tick_return_qpc"], row.get("transfer_return_qpc", 0)) <=
                    enter <= returned <= next_qpc, "clock read crossed its poll boundary")
            position, valid = sample.get("position_100ns"), sample.get("position_valid")
            require(type(valid) is bool and uint(position) and 0 <= position <= 600_000_000 and (valid or position == 0),
                    "invalid media position sample")
            by_seq[seq] = sample

        interval = [by_seq[row["seq"]] for row in bracket]
        costs = [(sample["return_qpc"] - sample["enter_qpc"]) * 10**6 / hz for sample in interval]
        ids = list(matched)
        around = {}
        for slot in missing_ids:
            if slot in matched:
                nearby = [slot]
            else:
                i = bisect_left(ids, slot)
                nearby = ids[i-1:i+1]
            around[slot] = [{"mapped_slot": i, **by_seq[matched[i]["seq"]]} for i in nearby]
        return {"status": "recorded-after-poll", "sample_count": len(interval),
                "invalid_position_count": sum(not sample["position_valid"] for sample in interval),
                "clock_read_bracket_us": {"total": sum(costs), "p95": percentile95(costs), "max": max(costs)},
                "reads_near_missing_slots": around, "expected_pts_vs_poll_time": "unknown"}
    except (ValueError, TypeError, KeyError, OverflowError) as e:
        return {"status": "unknown", "reason": str(e)}
