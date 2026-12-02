"""Analyze fixed-fixture D3D11 app-output ledgers without WGC."""

import argparse
import json
import math
from pathlib import Path
import subprocess

from fixture_frames import presentation_timestamps, read_markers, require
from make_fixture import DURATION, FIXTURE_RATES, FPS, hold_frames
from verify_pair import fixture_digest, is_digest, mapping, positive_int, read_json, verified_motion


SCHEMA = "mygo-app-output-qpc-v2"
LANES = ("mf", "libmpv-d3d11")
GAP_MS = 150
HOLD_LIMIT_MS = 350


def uint(value):
    return type(value) is int and value >= 0


def percentile95(values):
    return sorted(values)[math.ceil(0.95 * len(values)) - 1]


def vector(value, length):
    return isinstance(value, list) and len(value) == length and all(type(v) in (int, float) and math.isfinite(v) for v in value)


def inside(bounds, outer):
    return (outer[0] <= bounds[0] < bounds[2] <= outer[2] and
            outer[1] <= bounds[1] < bounds[3] <= outer[3])


def verify_geometry(trace):
    size, surface = trace.get("draw_size_px"), trace.get("surface_size_px")
    require(isinstance(size, list) and len(size) == 2 and all(positive_int(v) for v in size), "unknown drawing size")
    require(surface == [1920, 1080] and all(type(v) is int for v in surface) and
            type(trace.get("surface_dxgi_format")) is int and trace["surface_dxgi_format"] == 87,
            "unverified fixture texture")
    scale = trace.get("scene_scale")
    require(type(scale) in (int, float) and 0 < scale <= 100, "invalid scene scale")
    rect, markers = trace.get("video_rect_px"), trace.get("marker_rows_ltrb_px")
    require(vector(rect, 4) and rect[2] > 0 and rect[3] > 0, "unknown video quad")
    video = [rect[0], rect[1], rect[0] + rect[2], rect[1] + rect[3]]
    viewport = [0, 0, *size]
    require(isinstance(markers, list) and len(markers) == 2 and all(vector(b, 4) and inside(b, viewport) and inside(b, video) for b in markers) and
            markers[0][0] == markers[1][0] and markers[0][2] == markers[1][2] and markers[0][3] < markers[1][1],
            "unverified marker projection")
    first = mapping(trace.get("first_geometry"))
    projection, scissors = mapping(first.get("projection")), first.get("marker_scissors_ltrb_px")
    quad = mapping(first.get("quad"))
    require(first.get("quad_non_finite") is not True and quad.get("clip_mask") is False and
            all(vector(quad.get(key), 4) for key in ("rect_xywh_px", "uv_ltrb", "clip_xywh_px",
                                                      "transform0", "transform1", "transform2")),
            "missing or corrupt source quad")
    uv = quad["uv_ltrb"]
    require(-0.000001 <= uv[0] <= 240 / 1920 < 1200 / 1920 <= uv[2] <= 1.000001 and
            -0.000001 <= uv[1] <= 972 / 1080 < 1040 / 1080 <= uv[3] <= 1.000001,
            "source quad UV excludes marker strips")
    require(first.get("viewport_px") == size and first.get("scene_scale") == scale and
            projection.get("video_rect_px") == rect and projection.get("marker_rows_ltrb_px") == markers and
            type(first.get("covered_marker_rows")) is int and first["covered_marker_rows"] == 3 and
            isinstance(scissors, list) and len(scissors) == 2 and
            all(vector(sc, 4) and inside(marker, sc) and inside(sc, viewport) for marker, sc in zip(markers, scissors)),
            "unverified marker coverage by draw scissors")


def measurements(trace, receipt, ids, hold, fps=FPS):
    require(fps in FIXTURE_RATES, "unsupported fixture cadence")
    treatment = hold_frames(fps)
    require(isinstance(trace, dict) and trace.get("schema") == SCHEMA, "wrong trace schema")
    trace_fps = trace.get("fixture_fps", FPS)
    require(type(trace_fps) is int and trace_fps == fps, "trace fixture cadence differs")
    require(trace.get("backend") in LANES and is_digest(trace.get("exe_sha256")) and
            trace.get("fixture_receipt_sha256") == receipt, "unverified backend, executable or fixture")
    require(trace.get("renderer_bound") is True and trace.get("renderer_closed") is True and
            trace.get("failure") in (None, ""), "native trace incomplete")
    require(trace.get("geometry_failures") in (None, {}), "native geometry rejection recorded")
    verify_geometry(trace)
    hz, ending = (trace.get(k) for k in ("qpc_hz", "end_qpc_hz"))
    require(positive_int(hz) and positive_int(ending) and hz == ending and hz <= 10**10, "unverified QPC")
    require(all(uint(trace.get(k)) for k in ("qpc_pair_ticks_median", "readback_probe_ticks", "readback_probes")) and
            trace["readback_probes"] > 0, "missing probe cost")
    rows = trace.get("rows")
    require(isinstance(rows, list) and 1 <= len(rows) <= 8192, "incomplete ledger")
    start, end = ids
    wanted = list(range(start, end + 1))
    if hold:
        wanted = [i for i in wanted if not treatment["first"] <= i <= treatment["last"]]
    unique, intervals, duration = [], [], []
    draw0 = previous_return = last_ref = 0
    last_id = -1
    redraws = ui_only = repeated = 0
    after_interval = False
    for index, row in enumerate(rows, start=1):
        require(isinstance(row, dict) and positive_int(row.get("seq")) and row["seq"] == index, "ledger sequence gap")
        draw, enter, returned = (row.get(k) for k in ("draw_qpc", "present_enter_qpc", "present_return_qpc"))
        require(all(positive_int(v) for v in (draw, enter, returned)) and previous_return <= draw <= enter <= returned,
                "invalid draw/Present QPC")
        require(type(row.get("attempts")) is int and row["attempts"] == 1 and
                type(row.get("hresult")) is int and row["hresult"] == 0, "Present was unpaired, retried or rejected")
        previous_return = returned
        if index == 1:
            draw0 = draw
        ref = row.get("video_ref")
        require(uint(ref) and ref in (0, last_ref, index), "invalid or stale video reference")
        if ref != index:
            require("marker" not in row and "marker_source_pts_ns" not in row, "unexpected marker on an unprobed submission")
            if start <= last_id <= end and not after_interval:
                if ref == 0:
                    ui_only += 1
                else:
                    redraws += 1
            continue
        source_id = row.get("marker")
        require(uint(source_id) and source_id < DURATION * fps, "missing or invalid paired content marker")
        require(uint(row.get("marker_source_pts_ns")) and row["marker_source_pts_ns"] == source_id * 10**9 // fps,
                "fixture content PTS disagrees with marker")
        last_ref = index
        if source_id > end:
            after_interval = True
        if not start <= source_id <= end:
            continue
        require(not after_interval and source_id >= last_id, "video marker reversed")
        if source_id == last_id:
            require(hold and source_id == treatment["replacement"], "new image repeated a content marker")
            repeated += 1
            continue
        if unique:
            prev_id, prev_draw, prev_enter, prev_return = unique[-1]
            intervals.append({"from": prev_id, "to": source_id,
                              "draw_ms": (draw - prev_draw) * 1000 / hz,
                              "present_enter_ms": (enter - prev_enter) * 1000 / hz,
                              "present_return_ms": (returned - prev_return) * 1000 / hz})
        duration.append((returned - enter) * 1000 / hz)
        unique.append((source_id, draw, enter, returned))
        last_id = source_id
    require([frame[0] for frame in unique] == wanted and after_interval, "incomplete observed marker coverage")
    gaps = [gap for gap in intervals if gap["present_return_ms"] >= GAP_MS]
    if hold:
        control = ("matched" if len(gaps) == 1 and (gaps[0]["from"], gaps[0]["to"]) ==
                   (treatment["replacement"], treatment["last"] + 1) and
                   gaps[0]["present_return_ms"] <= HOLD_LIMIT_MS else "unknown")
    else:
        control = "matched" if not gaps else "gap-observed"
    longest = max(intervals, key=lambda gap: gap["present_return_ms"])
    hold_interval = next((gap for gap in intervals if
                          (gap["from"], gap["to"]) == (treatment["replacement"], treatment["last"] + 1)), None)
    return {
        "status": "measured-app-output", "backend": trace["backend"], "control": control, "fixture_fps": fps,
        "new_video_submissions": len(unique), "same_image_redraws": redraws, "no_video_batch_submissions": ui_only,
        "new_images_with_expected_repeated_marker": repeated, "gaps": gaps, "max_gap": longest,
        "draw_interval_p95_ms": percentile95([gap["draw_ms"] for gap in intervals]),
        "present_return_interval_p95_ms": percentile95([gap["present_return_ms"] for gap in intervals]),
        "present_call_p95_ms": percentile95(duration),
        "marker_fixture_pts_start_seconds": start / fps,
        "hold_excess_ms": hold_interval["present_return_ms"] - 1000 / fps if hold_interval else None,
        "diagnostic_cost": {
            "qpc_pair_median_us": trace["qpc_pair_ticks_median"] * 1_000_000 / hz,
            "readback_and_copy_cpu_ms": trace["readback_probe_ticks"] * 1000 / hz,
            "probe_calls": trace["readback_probes"],
            "capture_span_ms": (previous_return - draw0) * 1000 / hz,
        },
    }


def assess(trace, receipt, ids, hold, fps=FPS):
    try:
        return measurements(trace, receipt, ids, hold, fps)
    except (ValueError, OverflowError) as e:
        result = {"status": "unknown", "reason": str(e)}
        failure = mapping(trace).get("failure")
        if isinstance(failure, str) and failure:
            result["native_failure"] = failure
        return result


def audio_packets(root):
    command = ["ffprobe", "-v", "error", "-select_streams", "a:0", "-show_packets",
               "-show_data_hash", "sha256", "-show_entries", "packet=pts_time,duration_time,data_hash",
               "-of", "json", str(root / "high/index.m3u8")]
    return json.loads(subprocess.run(command, check=True, capture_output=True).stdout)["packets"]


def identify_fixture(root, manifest):
    digest = fixture_digest(root, manifest)
    receipt = read_json(root / "fixture-sha256.json")
    hold = "video_hold" in receipt
    require(not hold or receipt["video_hold"] == hold_frames(manifest["fixture"]["frame_rate"]), "unexpected video hold treatment")
    return digest, hold


def check_controls(normal, held, manifest):
    normal_sha, normal_hold = identify_fixture(normal, manifest)
    held_sha, held_hold = identify_fixture(held, manifest)
    require(not normal_hold and held_hold, "expected normal and 200 ms treatments")
    fixture = manifest["fixture"]
    fps, length = fixture["frame_rate"], fixture["duration_seconds"]
    treatment = hold_frames(fps)
    ids = list(range(fps * length))
    normal_playlist = normal / fixture["only_media_playlist"]
    held_playlist = held / fixture["only_media_playlist"]
    # Decode every marker and verify presentation timestamps, keeping the
    # six (30 fps) or twelve (60 fps) replacement slots in the timeline.
    timestamps = presentation_timestamps(normal_playlist, fps, length)
    require(presentation_timestamps(held_playlist, fps, length) == timestamps, "held video timestamps differ")
    require(read_markers(normal_playlist, len(ids)) == ids and read_markers(held_playlist, len(ids)) ==
            [treatment["replacement"] if treatment["first"] <= i <= treatment["last"] else i for i in ids],
            "encoded video injection did not match")
    base, test = audio_packets(normal), audio_packets(held)
    require(base and base == test and all(p.get("data_hash", "").startswith("SHA256:") for p in base),
            "AAC differs between treatments")
    start = float(base[0]["pts_time"])
    span = [(float(p["pts_time"]) - start, float(p["duration_time"])) for p in base]
    covered = [(pts, length) for pts, length in span if 9.8 <= pts <= 10.4]
    require(covered and covered[0][0] < 10 and sum(length for _, length in covered) > 0.5 and
            all(abs(next_pts - pts - length) < 0.001 for (pts, length), (next_pts, _) in zip(covered, covered[1:])),
            "encoded AAC does not cover the injection continuously")
    return {"normal_receipt": normal_sha, "hold_receipt": held_sha, "fixture_fps": fps, "hold_ms": 200,
            "encoded_frames_verified_per_asset": len(ids), "replaced_slots_inclusive": [treatment["first"], treatment["last"]],
            "audio_fixture": "identical-contiguous-aac-packets"}


def compare(traces, receipt, ids, hold, motion, manifest):
    require(len(traces) == len(LANES), "expected MF then libmpv")
    fps = manifest["fixture"]["frame_rate"]
    results = [assess(t, receipt, ids, hold, fps) for t in traces]
    if not all(r["status"] == "measured-app-output" for r in results):
        return {"status": "unknown", "runs": results}
    if (tuple(t["backend"] for t in traces) != LANES or
            any(traces[0][key] != traces[1][key] for key in ("exe_sha256", "draw_size_px", "video_rect_px",
                                                          "marker_rows_ltrb_px", "scene_scale", "qpc_hz"))):
        return {"status": "unknown", "reason": "backend order, executable, geometry or QPC differs", "runs": results}
    states = [verified_motion(manifest, lane, mapping(receipt)) for lane, receipt in zip(LANES, motion)]
    if len(states) != 2 or states[0] is None or states[0] is not states[1]:
        return {"status": "unknown", "reason": "unverified or different danmaku motion conditions", "runs": results}
    control = "matched" if all(run["control"] == "matched" for run in results) else "unknown"
    return {"status": "measured-app-output-pair", "fixture_fps": fps, "control": control, "runs": results}


def manifest_for_fps(manifest, fps):
    if fps == manifest["fixture"]["frame_rate"]:
        return manifest
    require(fps == 30, "unsupported fixture cadence")
    start, end = manifest["fixture"]["content_interval_seconds"]
    return {**manifest, "fixture": {**manifest["fixture"], "frame_rate": fps,
                                   "content_frame_ids_inclusive": [fps * start, fps * end - 1]}}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    mode = parser.add_mutually_exclusive_group(required=True)
    parser.add_argument("--fps", type=int, choices=FIXTURE_RATES, default=FPS)
    mode.add_argument("--check-fixture", type=Path)
    mode.add_argument("--check-controls", nargs=2, type=Path, metavar=("NORMAL", "HOLD"))
    mode.add_argument("--trace", nargs="+", type=Path)
    mode.add_argument("--geometry", type=Path, help="show only the bounded geometry diagnostic from a local trace")
    parser.add_argument("--fixture", type=Path)
    parser.add_argument("--motion", nargs=2, type=Path, metavar=("MF", "LIBMPV"))
    args = parser.parse_args()
    manifest = manifest_for_fps(read_json(Path(__file__).with_name("pair.json")), args.fps)
    try:
        if args.check_controls:
            result = check_controls(*args.check_controls, manifest)
        elif args.check_fixture:
            receipt, hold = identify_fixture(args.check_fixture, manifest)
            result = {"fixture_receipt_sha256": receipt, "fixture_fps": args.fps, "video_hold": hold}
        elif args.geometry:
            trace = read_json(args.geometry)
            require(mapping(trace).get("schema") == SCHEMA, "wrong geometry trace schema")
            fields = ("backend", "failure", "surface_size_px", "surface_dxgi_format", "draw_size_px", "scene_scale", "first_geometry", "geometry_failures")
            result = {key: trace[key] for key in fields if key in trace}
        else:
            require(args.fixture is not None, "--fixture is required with --trace")
            receipt, hold = identify_fixture(args.fixture, manifest)
            traces = [read_json(path) for path in args.trace]
            ids = manifest["fixture"]["content_frame_ids_inclusive"]
            if len(traces) == 1:
                result = assess(traces[0], receipt, ids, hold, args.fps)
            else:
                motion = [read_json(path) for path in args.motion] if args.motion else []
                result = compare(traces, receipt, ids, hold, motion, manifest)
    except (KeyError, TypeError, OSError, ValueError, subprocess.SubprocessError) as e:
        result = {"status": "unknown", "reason": str(e)}
    print(json.dumps(result, indent=2))
    return 2 if result.get("status") == "unknown" else 0


if __name__ == "__main__":
    raise SystemExit(main())
