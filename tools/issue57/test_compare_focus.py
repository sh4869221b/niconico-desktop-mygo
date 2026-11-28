import unittest

from compare_focus import compare


ANONYMOUS_NODE = str(0xFEDCBA989ABCDEF0)


def snapshot(runtime_id=None):
    return {
        "global_focus_started_utc": "2026-11-28T15:01:55.5932100+00:00",
        "global_focus_finished_utc": "2026-11-28T15:01:55.6533120+00:00",
        "global_focus_process_id": 100,
        "process_id": 100,
        "global_focus": {"focused": True, "runtime_id": runtime_id or [42, 12, -1698898192, -19088744],
                         "name": "private fixture description"},
    }


def event(name, time="5932103", node=ANONYMOUS_NODE, **fields):
    row = dict(utc=f"2026-11-28T15:01:55.{time}Z", event=name,
               surface_hwnd=15, node=node, tree_focus=node, state=True, foreground_focus_hwnd=15)
    return dict(row, **fields)


class FocusComparison(unittest.TestCase):
    def test_compares_signed_words_without_copying_snapshot_content(self):
        trace = [event("provider_get_focus"), event("provider_has_keyboard_focus", time="6000000")]
        same = compare(snapshot(), trace)
        self.assertEqual(same["result"], "same_node_suffix")
        self.assertTrue(same["surface_had_foreground_keyboard_focus"])
        self.assertNotIn("private fixture", str(same))
        other = compare(snapshot([42, 12, -1698898191, -19088744]), trace)
        self.assertEqual(other["result"], "different_node_suffix")

    def test_no_query_inside_capture_remains_inconclusive(self):
        trace = [event("provider_get_focus", time="5932099"), event("provider_get_focus", time="6533121")]
        self.assertEqual(compare(snapshot(), trace)["reason"], "no_provider_get_focus_in_capture")

    def test_no_matching_keyboard_focus_evidence_remains_inconclusive(self):
        trace = [event("provider_get_focus"), event("provider_has_keyboard_focus", time="6000000", node="91")]
        self.assertEqual(compare(snapshot(), trace)["reason"], "provider_has_keyboard_focus_unconfirmed")

    def test_retains_get_focus_disagreement_if_client_queries_the_other_element(self):
        client_node = str(int(ANONYMOUS_NODE) + 1)
        client = snapshot([42, 12, -1698898191, -19088744])
        trace = [event("provider_get_focus"),
                 event("provider_has_keyboard_focus", time="6000000", node=client_node,
                       tree_focus=ANONYMOUS_NODE, state=False)]
        result = compare(client, trace)
        self.assertEqual(result["result"], "inconclusive")
        self.assertEqual(result["reason"], "provider_has_keyboard_focus_unconfirmed")
        self.assertEqual(result["get_focus_suffix_relation"], "different_node_suffix")
        self.assertEqual(result["client_node_property_queries"], 1)
        self.assertEqual(result["provider_has_keyboard_focus_calls"], 0)

    def test_focus_change_and_foreign_process_are_distinguished(self):
        trace = [event("provider_get_focus"), event("focus_committed", time="6000000", node="91")]
        self.assertEqual(compare(snapshot(), trace)["reason"], "focus_changed_during_capture")
        foreign = dict(snapshot(), global_focus_process_id=400)
        self.assertEqual(compare(foreign, trace)["reason"], "client_focus_not_in_target_process")
