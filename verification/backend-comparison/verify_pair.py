"""Fail closed on conditions and window-only WGC evidence for the short pair."""

import argparse
import hashlib
import json
import math
from pathlib import Path
import re


GEOMETRY = ("outer_xywh_px", "client_xywh_px", "dwm_visible_xywh_px", "video_xywh_px", "marker_xywh_px")
WGC_FLAGS = ("scope_verified", "target_window_verified", "window_unoccluded", "original_gate_passed",
             "independent_movie_frames_verified", "independent_ui_witness_verified", "matched_observer_load_verified")
CLOCK_ERRORS = ("getter", "qpc", "invalid", "nonmonotonic", "post_copy")
CAPTURE_ERRORS = ("record_gaps", "readback_drops", "queue_drops", "unreadable_markers", "unresolved_acquisitions")


def digest(path):
    with path.open("rb") as handle:
        return hashlib.file_digest(handle, "sha256").hexdigest()


def read_json(path):
    return json.loads(path.read_text(encoding="utf-8-sig"))


def is_digest(value):
    return isinstance(value, str) and re.fullmatch(r"[0-9a-f]{64}", value) is not None


def fixture_digest(root, manifest):
    fixture = manifest["fixture"]
    receipt = root / "fixture-sha256.json"
    info = read_json(receipt)
    if info.get("schema") != "mygo-fixed-high-fixture-v1":
        raise ValueError("fixture receipt schema differs")
    for key in ("native_size", "frame_rate", "duration_seconds"):
        if info.get(key) != fixture[key]:
            raise ValueError(f"fixture {key} differs from manifest")
    segments = [f"seg{i:03d}.ts" for i in range(fixture["duration_seconds"] // 2)]
    paths = {"master.m3u8", "high/index.m3u8", "economy/index.m3u8"}
    paths.update(f"high/{name}" for name in segments)
    hashes = info.get("sha256", {})
    if set(hashes) != paths:
        raise ValueError("fixture file inventory differs from manifest")
    for relative, expected in hashes.items():
        path = root / relative
        if not path.resolve().is_relative_to(root.resolve()) or digest(path) != expected:
            raise ValueError(f"fixture checksum mismatch: {relative}")
    expected_entries = {
        fixture["entry_playlist"]: [fixture["only_media_playlist"]],
        fixture["only_media_playlist"]: segments,
        "economy/index.m3u8": ["../high/index.m3u8"],
    }
    for name, expected in expected_entries.items():
        lines = (root / name).read_text(encoding="ascii").splitlines()
        if [line for line in lines if line and not line.startswith("#")] != expected:
            raise ValueError("fixture playlists do not select only the expected local high stream")
    return digest(receipt)


def template(manifest):
    return {"runs": [{
        "lane": lane, "verified_backend": None, "candidate_sha": None, "exe_sha256": None, "fixture_receipt_sha256": None,
        "verified_entry_playlist": None, "verified_native_size": None, "verified_frame_rate": None,
        "first_source_position_zero": None, "controls": dict.fromkeys(manifest["controls"]),
        "geometry": dict.fromkeys((*GEOMETRY, "danmaku_origin_xy_px")),
        "display": {"dpi": None, "refresh_millihz": None, "same_monitor_verified": None},
        "observations": {"ui_danmaku_verified": None, "audio_clock_source": None, "audio_clock_verified": None,
                         "audio_clock_samples_ms": []},
        "wgc": {
            "scope": None, "observer_sha256": None, "config_sha256": None, **dict.fromkeys(WGC_FLAGS),
            "calibration": dict.fromkeys(manifest["admission"]["required_synthetic_cases"]),
            "clock": {"qpc_frequency_hz": None, "anchor_valid": None, "frequency_stable": None,
                      "max_lead_us": None, "max_age_us": None, "app_media_anchor_used": None,
                      "app_media_anchor_max_us": None, "errors": dict.fromkeys(CLOCK_ERRORS)},
            "capture_errors": dict.fromkeys(CAPTURE_ERRORS), "marker_ids": [],
        },
    } for lane in manifest["pair_order"]]}


def mapping(value):
    return value if isinstance(value, dict) else {}


def point(value, count):
    return isinstance(value, list) and len(value) == count and all(type(x) is int for x in value)


def rect(value):
    return point(value, 4) and value[2] > 0 and value[3] > 0


def within(inner, outer):
    x, y, w, h = inner
    X, Y, W, H = outer
    return X <= x and Y <= y and x + w <= X + W and y + h <= Y + H


def positive_int(value):
    return type(value) is int and value > 0


def in_bound(value, maximum):
    return type(value) in (int, float) and 0 <= value <= maximum and math.isfinite(value)


def all_zero(data, names):
    return all(type(data.get(name)) is int and data[name] == 0 for name in names)


def same_fields(expected, observed):
    return all(type(observed.get(k)) is type(v) and observed[k] == v for k, v in expected.items())


def verified_motion(manifest, lane, receipt):
    diagnostic = manifest["danmaku_diagnostic"]
    beginning = receipt.get("windows_animations_at_start")
    if (receipt.get("schema") != diagnostic["receipt_schema"] or receipt.get("backend") != lane or
            type(beginning) is not bool or receipt.get("windows_animations_at_finish") is not beginning or
            receipt.get("fixture_override_applied") is not True or receipt.get("display_state_changed") is not False):
        return None
    expected = {"mygo_reduce_motion": not beginning, "danmaku_shown": True, "danmaku_policy": diagnostic["policy"]}
    if not all(same_fields(expected, mapping(receipt.get(phase))) for phase in ("first", "last")):
        return None
    return beginning


def unknown_result(manifest, reasons):
    return {"video_timing": "unknown", "danmaku_condition": "unknown", "reasons": reasons,
            "ui_danmaku": dict.fromkeys(manifest["pair_order"], "unknown"),
            "audio_clock": dict.fromkeys(manifest["pair_order"], "unknown")}


def assess(manifest, evidence, exe_sha, receipt_sha, motion_receipts):
    failures = []
    result = unknown_result(manifest, failures)
    runs = evidence.get("runs")
    if not isinstance(runs, list) or [mapping(run).get("lane") for run in runs] != manifest["pair_order"]:
        failures.append("missing, repeated or out-of-order lanes")
        return result
    fixture, gate = manifest["fixture"], manifest["admission"]
    expected_ids = list(range(fixture["content_frame_ids_inclusive"][0], fixture["content_frame_ids_inclusive"][1] + 1))
    motion_states = []
    pair_keys = []
    for run in runs:
        lane = run["lane"]

        def require(condition, reason):
            if not condition:
                failures.append(f"{lane}: {reason}")

        identity = (run.get("candidate_sha") == manifest["candidate"]["sha"] and run.get("exe_sha256") == exe_sha and
                    run.get("verified_backend") == lane)
        fixed_stream = (run.get("fixture_receipt_sha256") == receipt_sha and run.get("verified_entry_playlist") == fixture["entry_playlist"] and
                        run.get("verified_native_size") == fixture["native_size"] and run.get("verified_frame_rate") == fixture["frame_rate"] and
                        run.get("first_source_position_zero") is True)
        require(identity, "candidate, executable or backend identity not verified")
        require(fixed_stream, "fixed high stream/start not verified")
        require(same_fields(manifest["controls"], mapping(run.get("controls"))), "shared controls not verified")
        motion = verified_motion(manifest, lane, mapping(motion_receipts.get(lane)))
        require(motion is not None, "fixture danmaku override or stable Windows motion state not verified")
        motion_states.append(motion)
        geometry, display, wgc = (mapping(run.get(k)) for k in ("geometry", "display", "wgc"))
        valid_rects = all(rect(geometry.get(k)) for k in GEOMETRY)
        require(valid_rects and geometry["outer_xywh_px"] == manifest["window"]["requested_outer_xywh_px"] and
                within(geometry["client_xywh_px"], geometry["outer_xywh_px"]) and
                within(geometry["dwm_visible_xywh_px"], geometry["outer_xywh_px"]) and
                within(geometry["video_xywh_px"], geometry["client_xywh_px"]) and
                within(geometry["marker_xywh_px"], geometry["video_xywh_px"]) and
                point(geometry.get("danmaku_origin_xy_px"), 2) and
                within([*geometry["danmaku_origin_xy_px"], 1, 1], geometry["video_xywh_px"]),
                "physical window/video/marker/danmaku coordinates not verified")
        require(display.get("same_monitor_verified") is True and all(positive_int(display.get(k)) for k in ("dpi", "refresh_millihz")),
                "monitor/DPI/refresh not verified")
        require(wgc.get("scope") == gate["wgc_scope"] and all(wgc.get(k) is True for k in WGC_FLAGS) and
                all(is_digest(wgc.get(k)) for k in ("observer_sha256", "config_sha256")), "window-only WGC scope or observer admission not verified")
        calibration = mapping(wgc.get("calibration"))
        require(all(calibration.get(k) is True for k in gate["required_synthetic_cases"]), "synthetic calibration missing or rejected")
        clock = mapping(wgc.get("clock"))
        anchor_used = clock.get("app_media_anchor_used")
        require(clock.get("anchor_valid") is True and clock.get("frequency_stable") is True and
                positive_int(clock.get("qpc_frequency_hz")) and all_zero(mapping(clock.get("errors")), CLOCK_ERRORS) and
                in_bound(clock.get("max_lead_us"), gate["wgc_future_lead_max_us"]) and
                in_bound(clock.get("max_age_us"), gate["wgc_stale_age_max_us"]) and
                (anchor_used is False or anchor_used is True and in_bound(clock.get("app_media_anchor_max_us"), gate["app_media_anchor_max_us_when_used"])),
                "clock evidence missing or outside limits")
        require(all_zero(mapping(wgc.get("capture_errors")), CAPTURE_ERRORS), "capture loss or unreadable evidence")
        ids = wgc.get("marker_ids")
        require(isinstance(ids, list) and all(type(v) is int for v in ids) and
                list(dict.fromkeys(ids)) == expected_ids and all(a <= b for a, b in zip(ids, ids[1:])),
                "ordered video marker coverage is incomplete")
        pair_keys.append((geometry, display, wgc.get("observer_sha256"), wgc.get("config_sha256"), clock.get("qpc_frequency_hz"), anchor_used))

        observations = mapping(run.get("observations"))
        if identity and fixed_stream and observations.get("ui_danmaku_verified") is True:
            result["ui_danmaku"][lane] = "observed"
        audio_source = "libmpv-audio-pts" if lane == "libmpv-d3d11" else "qualified-process-audio-clock"
        samples = observations.get("audio_clock_samples_ms")
        if (identity and fixed_stream and observations.get("audio_clock_verified") is True and
                observations.get("audio_clock_source") == audio_source and
                isinstance(samples, list) and len(samples) >= 2 and
                all(in_bound(v, fixture["duration_seconds"] * 1000) for v in samples) and
                all(a < b for a, b in zip(samples, samples[1:]))):
            result["audio_clock"][lane] = "advancing"
    if all(state is not None for state in motion_states):
        if motion_states[0] is motion_states[1]:
            result["danmaku_condition"] = "matched"
        else:
            failures.append("original Windows animation state differs between lanes")
    if pair_keys[0] != pair_keys[1]:
        failures.append("physical geometry, display, observer configuration or clock basis differs")
    if not failures:
        result["video_timing"] = "qualified-for-short-pair"
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--template", action="store_true")
    mode.add_argument("--check-fixture", action="store_true")
    parser.add_argument("--evidence", type=Path)
    parser.add_argument("--exe", type=Path)
    parser.add_argument("--fixture", type=Path)
    parser.add_argument("--motion-mf", type=Path)
    parser.add_argument("--motion-libmpv", type=Path)
    args = parser.parse_args()
    manifest = read_json(Path(__file__).with_name("pair.json"))
    if args.template:
        print(json.dumps(template(manifest), indent=2, ensure_ascii=True))
        return 0
    if args.check_fixture:
        if not args.fixture:
            parser.error("provide --fixture")
        try:
            print(fixture_digest(args.fixture, manifest))
            return 0
        except (OSError, ValueError, TypeError, AttributeError):
            print("unknown: fixture could not be verified")
            return 2
    if not (args.evidence and args.exe and args.fixture):
        parser.error("provide --evidence, --exe and --fixture")
    try:
        motion_receipts = {}
        for lane, path in (("mf", args.motion_mf), ("libmpv-d3d11", args.motion_libmpv)):
            if path is not None:
                try:
                    motion_receipts[lane] = read_json(path)
                except (OSError, ValueError):
                    pass  # The motion gate identifies the missing lane.
        result = assess(manifest, mapping(read_json(args.evidence)), digest(args.exe), fixture_digest(args.fixture, manifest), motion_receipts)
    except (OSError, ValueError, TypeError, AttributeError):
        result = unknown_result(manifest, ["evidence, executable, or fixture could not be verified"])
    print(json.dumps(result, indent=2))
    return 0 if result["video_timing"] == "qualified-for-short-pair" else 2


if __name__ == "__main__":
    raise SystemExit(main())
