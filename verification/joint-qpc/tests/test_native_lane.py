from pathlib import Path
import sys
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "runtime"))
from bridge_tools import verify_mode

HZ = 10_000_000
META = {"clock_mode": "qpc-native", "joint_series": "on"}


def capture():
    # 261s with 16,683 native calls and one retained window around 196s.
    count = 16683
    start, end = HZ, 262 * HZ
    empty = dict(QPCBefore=0, GoNS=0, QPCAfter=0, OK=False)
    bridge = dict(Mode="qpc-native", Method="native-qpc-v1", Frequency=HZ,
                  EndFrequency=HZ, Begin={"QPC": start}, End={"QPC": end},
                  BeginRead=empty.copy(), EndRead=empty.copy(), ReadFailures=0,
                  Bound=True, Invalid=0, Failures=0, Nonce="0" * 32, PID=1,
                  TID=2, ProcessCreated=3, ThreadCreated=4, Attempts=count)
    rows = []
    for i in range(count):
        at = start + 100 + i * (end - start - 1000) // count
        rows.append(dict(Seq=i + 1, QPCEnter=at, QPCReturn=at + 100, BridgeValid=True,
                         QPCEnterOK=True, QPCReturnOK=True, NativeCalls=1, TIDEnter=2,
                         TIDReturn=2, Operation=8 + i % 2, Role=1,
                         GoEnterBeforeQPC=0, GoReturnAfterQPC=0, GoEnterOK=False,
                         GoReturnOK=False))
    at = 196 * HZ
    events = [dict(Stream=stream, Seq=100 + i, Lo=at + i, Hi=at + i)
              for stream in range(3) for i in range(3)]
    window = dict(Start=at-HZ//2, End=at+HZ//2, PreComplete=True, PostComplete=True,
                  Missing=[0]*3, Dropped=[0]*3, Overflow=0, Events=events)
    joint = dict(Schema="mygo-joint-native-qpc-v1", Enabled=True, Hz=HZ,
                 OriginFromBridge=100, Overflow=0, PendingOverflow=0, InvalidFences=0,
                 ContextChanges=0, WriterMismatch=0, PreAnchor=0, Dropped=[0]*3,
                 Unresolved=[0]*3, Sequences=[15000, 30000, 15000], Windows=[window],
                 WindowCapacity=4)
    return dict(Acquisition=dict(Bridge=bridge, Rows=rows, Started=count, Total=count,
                                 Dropped=0, PendingConflicts=0, BoundaryMissing=0), Joint=joint,
                Rows=[dict(Stats=dict(IDHR=0, StatsHR=0, QPC=at, Hz=HZ, SyncRefresh=1, Refresh=1))])


class NativeLane(unittest.TestCase):
    def test_long_run_valid(self):
        self.assertEqual(verify_mode(capture(), META), "qpc-native")

    def test_midrun_loss_or_identity_change_rejects(self):
        for fault, token in [("qpc", "sequence/QPC"), ("thread", "TID"),
                             ("sample", "attempt coverage"), ("context", "ContextChanges"),
                             ("tail", "Unresolved"), ("window", "incomplete"),
                             ("event", "sequence discontinuity"),
                             ("missing", "window stream missing"), ("dxgi", "frequency mismatch")]:
            with self.subTest(fault=fault):
                doc = capture()
                joint = doc["Joint"]
                win = joint["Windows"][0]
                rows = doc["Acquisition"]["Rows"]
                mid = 12500
                if fault == "qpc":
                    rows[mid]["QPCEnter"] = rows[mid-1]["QPCEnter"]
                elif fault == "thread":
                    rows[mid]["TIDReturn"] = 3
                elif fault == "sample":
                    rows.pop(mid)
                elif fault == "context":
                    joint["ContextChanges"] = 1
                elif fault == "tail":
                    joint["Unresolved"][0] = 3
                elif fault == "window":
                    win["PostComplete"] = False
                elif fault == "event":
                    win["Events"].pop(1)
                elif fault == "dxgi":
                    doc["Rows"][0]["Stats"]["Hz"] += 1
                else:
                    win["Events"] = [e for e in win["Events"] if e["Stream"] != 0]
                with self.assertRaisesRegex(ValueError, token):
                    verify_mode(doc, META)

    def test_legacy_midrun_bracket_failure_preserved(self):
        doc = capture()
        a = doc["Acquisition"]
        b = a["Bridge"]
        b.update(Mode="qpc", Method="qpc-go-qpc-v3")
        for target, name in (("BeginRead", "Begin"), ("EndRead", "End")):
            at = b[name]["QPC"]
            b[target] = dict(QPCBefore=at, GoNS=at, QPCAfter=at, OK=True)
        for i, row in enumerate(a["Rows"]):
            at, end = row["QPCEnter"], row["QPCReturn"]
            row.update(OuterEnter=at, NativeEnter=at, NativeReturn=end, OuterExit=end,
                       GoEnterBeforeQPC=at, GoReturnAfterQPC=end, GoEnterOK=True, GoReturnOK=True)
            if i in (12500, 12501):
                row["GoReturnAfterQPC"] += 2696
        with self.assertRaisesRegex(ValueError, "unchanged 100us limit"):
            verify_mode(doc, {"clock_mode": "qpc"})
        with self.assertRaisesRegex(ValueError, "mode mismatch"):
            verify_mode(doc, META)
