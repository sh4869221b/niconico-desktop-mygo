package naturalobs

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// The CI consumer runs the Python diagnostic gate on these actual Go types.
// All values are synthetic, including clock, process and thread identity.
func TestWriteNativeWireFixture(t *testing.T) {
	path := os.Getenv("MYGO_TEST_NATIVE_WIRE_PATH")
	if path == "" {
		t.Skip("fixture output requested only by the Go/Python integration test")
	}

	const hz = 10_000_000
	const count = 650
	const start = hz
	joint := newJoint(hz)
	joint.Schema = nativeJointSchema
	report := AcquisitionReport{
		Mode: "boundary", Started: count, Total: count,
		Bridge: BridgeReport{
			Method: "native-qpc-v1", Mode: "qpc-native", Bound: true,
			Frequency: hz, EndFrequency: hz, Attempts: count,
			Begin: BridgeClock{QPC: start}, End: BridgeClock{QPC: 5 * hz},
			PID: 1, TID: 2, ProcessCreated: 3, ThreadCreated: 4, Nonce: strings.Repeat("0", 32),
		},
	}
	for i := range count {
		at := start + 100 + int64(i)*hz/200
		event := AcquisitionEvent{
			Seq: int64(i + 1), Role: AcqWriter, Operation: AcqAcquire + i%2,
			Surface: 1, Generation: 1, NativeCalls: 1,
			QPCEnter: at, QPCReturn: at + 100, TIDEnter: 2, TIDReturn: 2,
			QPCEnterOK: true, QPCReturnOK: true, BridgeValid: true,
		}
		report.Rows = append(report.Rows, event)
		joint.acquisition(event)
		if i%2 == 1 {
			joint.directNote(jointUI, 0, at+200, true)
			joint.directNote(jointClock, int64(i)*5000, at+300, true)
		}
	}
	joint.OriginFromBridge = joint.origin - start
	doc := struct {
		Acquisition AcquisitionReport
		Joint       JointReport
		Rows        []Sample
	}{report, joint.finish(), []Sample{{Stats: Stats{Hz: hz, QPC: 2 * hz, Refresh: 1, SyncRefresh: 1}}}}
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}
