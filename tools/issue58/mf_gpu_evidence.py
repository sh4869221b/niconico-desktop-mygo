"""Classify MF playback using app counters and reviewed Windows trace aggregates."""

import argparse
import json
from pathlib import Path
import re


PHASES = ("playback", "after_seek")
LUID = re.compile(r"0x[0-9a-f]{8}_0x[0-9a-f]{8}", re.IGNORECASE)
CLSID = re.compile(r"[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}", re.IGNORECASE)


def count(values, key):
    value = values.get(key, 0)
    if type(value) is not int or value < 0:
        raise ValueError(f"{key} must be a nonnegative integer")
    return value


def adapter_luid(adapter):
    luid = adapter.get("luid", "")
    if not LUID.fullmatch(luid):
        return ""
    return luid.lower()


def classify_decoder(trace, device):
    phases = {}
    for name in PHASES:
        phase = trace.get(name, {})
        identity = phase.get("decoder_clsid", "").strip("{}").lower()
        hardware = count(phase, "video_decode_submissions")
        software = count(phase, "software_outputs")
        state = "unverified"
        if (phase.get("complete") is True and CLSID.fullmatch(identity)
                and "software_outputs" in phase and "video_decode_submissions" in phase):
            luid = adapter_luid(phase)
            if hardware and luid and luid == adapter_luid(device) and device.get("software") is False:
                state = "mixed" if software else "hardware"
            elif software and not hardware:
                state = "software"
        phases[name] = {"state": state, "decoder_clsid": identity if CLSID.fullmatch(identity) else ""}

    states = {phase["state"] for phase in phases.values()}
    if len(states) == 1:
        decode = states.pop()
    elif "mixed" in states or {"hardware", "software"} <= states:
        decode = "mixed"
    else:
        decode = "unverified"
    return decode, phases


def classify_delivery(engine, decode):
    shared, raster = count(engine, "shared_views"), count(engine, "raster_rgba_views")
    staged, rgba = count(engine, "staging_copies"), count(engine, "readback_rgba")
    if shared and raster:
        return "shared_bgra_and_cpu_rgba"
    if raster:
        return "cpu_rgba_from_readback" if rgba else "cpu_rgba_source_unverified"
    if not shared:
        return "no_frame_at_draw"
    if staged or rgba:
        return "shared_bgra_with_readback_activity"
    renderer = engine.get("renderer_adapter", {})
    if (not adapter_luid(renderer) or renderer.get("software") is not False
            or engine.get("renderer_adapter_changed") is not False):
        return "shared_bgra_renderer_unverified"
    if decode == "software":
        return "gpu_display_only"
    if decode == "hardware":
        return "gpu_shared_bgra_no_app_cpu_copy"
    return "gpu_shared_bgra_decode_unverified"


def startup_observation(engine):
    if engine.get("device_status") != "ready":
        return "device_unavailable"
    picture = count(engine, "first_picture_us")
    readback = count(engine, "first_readback_request_us")
    if not picture:
        return "no_prepared_picture_with_readback" if readback else "no_prepared_picture_before_any_readback"
    if count(engine, "startup_released_us"):
        return "released"
    if count(engine, "first_shared_view_us") or count(engine, "raster_rgba_views"):
        return "draw_input_startup_unreleased"
    return "prepared_picture_readback_before_draw" if readback else "prepared_picture_no_draw_or_readback"


def compare(app, trace):
    run, pid, mode = app.get("run"), app.get("pid"), app.get("mode")
    if not run or type(pid) is not int or pid <= 0 or mode not in ("baseline", "independent"):
        raise ValueError("invalid app run, PID or MF mode")
    if trace and (run, pid, mode) != (trace.get("run"), trace.get("pid"), trace.get("mode")):
        raise ValueError("app and Windows evidence identify different runs")

    engines = app.get("engines", {})
    traced_engines = trace.get("engines", {})
    if traced_engines.keys() - engines.keys():
        raise ValueError("Windows evidence includes an unknown MF engine")
    results = {}
    for engine_id, engine in engines.items():
        decode, phases = classify_decoder(traced_engines.get(engine_id, {}), engine.get("mf_device", {}))
        results[engine_id] = {
            "decode": decode, "phases": phases, "delivery": classify_delivery(engine, decode),
            "startup": startup_observation(engine),
        }

    failures = []
    if app.get("policy") != "required":
        failures.append("required device policy was not used")
    if app.get("startup_probe"):
        failures.append("forced startup readback belongs to a separate observation run")
    if app.get("startup_only") is not False or app.get("startup_ok") is not True:
        failures.append("normal player startup failed or was not measured")
    if not engines:
        failures.append("no MF engines were measured")
    for engine_id, result in results.items():
        if engines[engine_id].get("device_status") != "ready":
            failures.append(f"engine {engine_id}: hardware video device unavailable")
        if result["decode"] != "hardware":
            failures.append(f"engine {engine_id}: {result['decode']} decode")
        if result["startup"] != "released":
            failures.append(f"engine {engine_id}: {result['startup']}")
        if result["delivery"] in ("no_frame_at_draw", "cpu_rgba_source_unverified", "shared_bgra_renderer_unverified"):
            failures.append(f"engine {engine_id}: {result['delivery']}")
        if app.get("closed_engines", {}).get(engine_id) is not True:
            failures.append(f"engine {engine_id}: shutdown unconfirmed")
    return {"mode": mode, "engines": results, "gpu_required": "fail" if failures else "pass", "failures": failures}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("app", type=Path, help="JSON object from the mf-gpu summary line")
    parser.add_argument("trace", type=Path, nargs="?", help="locally reviewed Windows trace aggregate JSON")
    args = parser.parse_args()
    try:
        app = json.loads(args.app.read_text(encoding="utf-8-sig"))
        trace = json.loads(args.trace.read_text(encoding="utf-8-sig")) if args.trace else {}
        result = compare(app, trace)
    except (AttributeError, OSError, TypeError, ValueError) as err:
        parser.exit(2, f"invalid MF GPU evidence: {err}\n")
    print(json.dumps(result, indent=2))
    return int(result["gpu_required"] != "pass")


if __name__ == "__main__":
    raise SystemExit(main())
