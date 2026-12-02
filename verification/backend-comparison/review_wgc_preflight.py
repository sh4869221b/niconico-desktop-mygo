"""Review a sanitized synthetic self-window WGC report. No capture or playback."""

import argparse
import json
from pathlib import Path
import re
import sys

from verify_pair import CLOCK_ERRORS, all_zero, in_bound, mapping, positive_int, read_json


REPORT_SCHEMA = "own-window-wgc-native-smoke-sanitized-v1"
NATIVE_SCHEMA = "own-window-wgc-synthetic-v1"


def known_case(case, attempts, reasons, details=None):
    return {"case": case, "attempts": attempts, "status": "unknown" if reasons else "matched",
            "reasons": reasons, "details": details or {}}


def clock_problem(clock, native_frequency, limits):
    # Frequency or the legacy FutureVsArrival count alone cannot establish
    # the units, origin and ordering of both axes.
    frequency = clock.get("qpc_frequency_hz")
    anchor_used = clock.get("app_media_anchor_used")
    if (clock.get("same_qpc_axis_verified") is not True or clock.get("original_clock_gate_passed") is not True or
            clock.get("anchor_valid") is not True or clock.get("frequency_stable") is not True or
            not positive_int(frequency) or not positive_int(native_frequency) or frequency != native_frequency):
        return "clock-basis-unverified"
    if (not in_bound(clock.get("max_lead_us"), limits["wgc_future_lead_max_us"]) or
            not in_bound(clock.get("max_age_us"), limits["wgc_stale_age_max_us"]) or
            not all_zero(mapping(clock.get("errors")), CLOCK_ERRORS) or
            not (anchor_used is False or anchor_used is True and
                 in_bound(clock.get("app_media_anchor_max_us"), limits["app_media_anchor_max_us_when_used"]))):
        return "normalized-clock-outside-limits-or-incomplete"
    return None


def review_case(row, case, source, limits):
    if row is None:
        return known_case(case, None, ["case-evidence-missing"])
    attempts = row.get("attempts")
    if type(attempts) is int and attempts == 0:
        return known_case(case, 0, ["not-run"])
    if type(attempts) is not int or attempts != 1:
        return known_case(case, None, ["attempt-count-not-verified"])
    native = mapping(row.get("anonymous_report"))
    if not native:
        return known_case(case, 1, ["native-report-missing"])
    counters = mapping(native.get("Counters"))
    reasons = []
    if (native.get("Schema") != NATIVE_SCHEMA or native.get("Build") != source or native.get("Case") != case or
            native.get("SyntheticOnly") is not True or native.get("WindowOnly") is not True or
            any(native.get(name) is not False for name in ("RawFramesSaved", "AudioCaptured", "BorderDisabled"))):
        reasons.append("observer-identity-or-scope-not-verified")
    if native.get("ErrorStage") or native.get("ErrorHRESULT"):
        reasons.append("native-api-error-reported")
    if native.get("OwnWindowClosed") is not True or native.get("CaptureCloseCallsSucceeded") is not True:
        reasons.append("cleanup-not-verified")
    if native.get("CaseContractMatched") is not True:
        reasons.append("synthetic-contract-not-accepted")
    if case == "normal":
        if not all_zero(counters, ("IdentityFailures", "PaintFailures", "GeneratorSkippedFrames")):
            reasons.append("normal-window-or-producer-integrity-not-verified")
        if not all_zero(counters, ("RecordSequenceGaps", "ReadbackDrops")):
            reasons.append("normal-capture-integrity-not-verified")
        if not all_zero(native, ("UnreadableVideo", "UnreadableHeartbeat", "MarkerTupleNotInGenerator")):
            reasons.append("independent-markers-not-verified")
        if not all_zero(native, ("MissingSubmittedFrames", "MissingGeneratedFrames")) or native.get("EndMarkerSeen") is not True:
            reasons.append("normal-marker-coverage-incomplete")
        if not all_zero(counters, ("TimestampFailures", "TimestampOrderErrors")):
            reasons.append("native-timestamp-errors-or-missing-evidence")
        problem = clock_problem(mapping(row.get("normalized_clock")), native.get("RawQPCFrequency"), limits)
        if problem:
            reasons.append(problem)
    # The labels describe reported counters only. Notification count and
    # MapsBusy are neither a frame denominator nor proof of frame loss.
    details = {}
    for name in ("MissingSubmittedFrames", "MissingGeneratedFrames", "UnreadableVideo", "UnreadableHeartbeat"):
        value = native.get(name)
        if type(value) is int and value >= 0:
            details[name] = value
    for name in ("Notifications", "Acquisitions", "ReadbackDrops", "MapsBusy", "FutureVsArrival"):
        value = counters.get(name)
        if type(value) is int and value >= 0:
            details[name] = value
    return known_case(case, 1, reasons, details)


def review(report, manifest):
    result = {"synthetic_preflight": "unknown", "mygo_video_timing": "unknown", "cases": [], "reasons": []}
    limits = manifest["admission"]
    required = limits["required_synthetic_cases"]
    source = report.get("source")
    scope = mapping(report.get("scope_review"))
    if (report.get("schema") != REPORT_SCHEMA or not isinstance(source, str) or re.fullmatch(r"[0-9a-f]{40}", source) is None or
            any(scope.get(k) is not True for k in ("standalone_synthetic_only", "own_new_window_only",
                                                  "cursor_capture_disabled_and_verified_by_program", "capture_border_not_disabled",
                                                  "no_other_apps_or_audio_or_real_video_used", "normal_windows_privilege",
                                                  "no_persistent_settings_install_or_security_change")) or
            scope.get("target_selection_argument_or_picker") is not False):
        result["reasons"].append("standalone-self-window-scope-unverified")
    cases = report.get("cases")
    if not isinstance(cases, list) or any(not isinstance(x, dict) or x.get("case") not in required for x in cases):
        result["reasons"].append("case-inventory-unverified")
        return result
    by_case = {row["case"]: row for row in cases}
    if len(by_case) != len(cases) or list(by_case) != [x for x in required if x in by_case]:
        result["reasons"].append("case-order-or-identity-unverified")
    result["cases"] = [review_case(by_case.get(case), case, source, limits) for case in required]
    if result["cases"][0]["status"] != "matched":
        result["reasons"].append("stop-at-normal-control")
    if not result["reasons"] and all(case["status"] == "matched" for case in result["cases"]):
        result["synthetic_preflight"] = "matched-self-window-only"
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("report", help="local sanitized JSON file, or - for stdin")
    args = parser.parse_args()
    manifest = read_json(Path(__file__).with_name("pair.json"))
    try:
        data = json.load(sys.stdin) if args.report == "-" else read_json(Path(args.report))
        result = review(mapping(data), manifest)
    except (OSError, ValueError):
        result = {"synthetic_preflight": "unknown", "mygo_video_timing": "unknown", "cases": [],
                  "reasons": ["report-unreadable"]}
    print(json.dumps(result, indent=2))
    return 0 if result["synthetic_preflight"] == "matched-self-window-only" else 2


if __name__ == "__main__":
    raise SystemExit(main())
