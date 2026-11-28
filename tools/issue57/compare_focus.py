"""Compare a fresh Windows UIA snapshot to the target application's provider trace."""

import argparse
from datetime import datetime, timezone
import json
from pathlib import Path
import re


def utc_ns(value):
    match = re.fullmatch(r"(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.(\d{1,9}))?(?:Z|\+00:00)", value)
    if not match:
        raise ValueError("expected a UTC timestamp")
    second = datetime.fromisoformat(match[1]).replace(tzinfo=timezone.utc)
    return int(second.timestamp()) * 1_000_000_000 + int((match[2] or "").ljust(9, "0"))


def runtime_suffix(runtime_id):
    # UIA replaces the leading append marker with the fragment's prefix.
    # MyGo supplies the node ID as a signed low word then a signed high word.
    if not isinstance(runtime_id, list) or len(runtime_id) < 3:
        return None
    low, high = runtime_id[-2:]
    if not all(type(word) is int and -(1 << 31) <= word < (1 << 31) for word in (low, high)):
        return None
    return str((low & 0xFFFFFFFF) | ((high & 0xFFFFFFFF) << 32))


def compare(snapshot, trace):
    counts = {"provider_get_focus_calls": 0, "provider_has_keyboard_focus_calls": 0}

    def inconclusive(reason, **evidence):
        return dict(result="inconclusive", reason=reason, **counts, **evidence)

    start = utc_ns(snapshot["global_focus_started_utc"])
    end = utc_ns(snapshot["global_focus_finished_utc"])
    if end < start:
        return inconclusive("invalid_snapshot_interval")
    focused = snapshot.get("global_focus")
    if not isinstance(focused, dict) or snapshot.get("global_focus_process_id") != snapshot["process_id"]:
        return inconclusive("client_focus_not_in_target_process")
    client_node = runtime_suffix(focused.get("runtime_id"))
    if focused.get("focused") is not True or client_node in (None, "0"):
        return inconclusive("client_focus_or_runtime_id_unavailable")

    observed = [row for row in trace if row["event"] in (
        "focus_committed", "provider_get_focus", "provider_has_keyboard_focus")
        and start <= utc_ns(row["utc"]) <= end]
    gets = [row for row in observed if row["event"] == "provider_get_focus"]
    counts["provider_get_focus_calls"] = len(gets)
    if not gets:
        return inconclusive("no_provider_get_focus_in_capture")
    candidates = {(row["surface_hwnd"], row["node"]) for row in gets if row.get("state") is True}
    if len(candidates) != 1 or any(row.get("state") is not True for row in gets):
        return inconclusive("provider_focus_not_stable")

    surface, node = candidates.pop()
    if not surface or node == "0" or any(row["tree_focus"] != node for row in gets):
        return inconclusive("provider_tree_and_result_disagree")
    if any(row["event"] == "focus_committed" and row["surface_hwnd"] == surface and row["tree_focus"] != node
           for row in observed):
        return inconclusive("focus_changed_during_capture")
    focus_properties = [row for row in observed if row["event"] == "provider_has_keyboard_focus"
                        and row["surface_hwnd"] == surface]
    properties = [row for row in focus_properties if row["node"] == node]
    counts["provider_has_keyboard_focus_calls"] = len(properties)
    relation = "same_node_suffix" if client_node == node else "different_node_suffix"
    evidence = dict(get_focus_suffix_relation=relation,
                    client_node_property_queries=sum(row["node"] == client_node for row in focus_properties),
                    surface_had_foreground_keyboard_focus=all(row.get("foreground_focus_hwnd") == surface for row in gets))
    if not properties or any(row.get("state") is not True or row["tree_focus"] != node for row in properties):
        return inconclusive("provider_has_keyboard_focus_unconfirmed", **evidence)
    return dict(result=relation, **evidence, **counts)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("snapshot", type=Path)
    parser.add_argument("trace", type=Path)
    args = parser.parse_args()
    try:
        snapshot = json.loads(args.snapshot.read_text(encoding="utf-8-sig"))
        with args.trace.open(encoding="utf-8-sig") as trace:
            summary = compare(snapshot, (json.loads(line) for line in trace if line.strip()))
    except (OSError, ValueError, KeyError, TypeError):
        parser.exit(2, "Could not read the UIA snapshot or provider trace.\n")
    print(json.dumps(summary, indent=2))
