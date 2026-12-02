package naturalobs

import "testing"

func TestNativeJointLongRun(t *testing.T) {
	for _, fault := range []string{"none", "clock loss", "generation", "writer key"} {
		t.Run(fault, func(t *testing.T) {
			const hz = 10_000_000
			j := newJoint(hz)
			j.Schema = nativeJointSchema
			context := jointContext{epoch: 1, host: 2, source: 3, arm: 4, generation: 5}
			for i := range 261 * 60 {
				c := context
				at := int64(i)*hz/60 + hz
				center := i == 196*60
				if center && fault == "generation" {
					c.generation++
				}
				if !j.acceptContext(c) {
					continue
				}
				e := AcquisitionEvent{
					Surface: 11, Generation: c.generation, Role: AcqWriter, Operation: AcqAcquire,
					Key: 0, BridgeValid: true, QPCEnterOK: true, QPCReturnOK: true,
					QPCEnter: at + 100, QPCReturn: at + 200,
				}
				j.acquisition(e)
				e.Operation = AcqRelease
				e.QPCEnter, e.QPCReturn = at+300, at+400
				if center && fault == "writer key" {
					e.Key = 1
				}
				j.acquisition(e)
				j.directNote(jointClock, int64(i)*1_000_000/60, at+500, !(center && fault == "clock loss"))
				j.directNote(jointUI, 0, at+600, true)
				if center || fault == "generation" && i == 196*60+1 {
					j.trigger(at+600-j.origin, "synthetic retained window")
				}
			}
			r := j.finish()
			if r.Unresolved != [3]uint64{} || r.UnresolvedTail != 0 || r.WindowCount == 0 || !r.Windows[0].PostComplete {
				t.Fatalf("missing direct-stream closure or retained window")
			}
			switch fault {
			case "none":
				if r.Sequences != [3]uint64{15660, 31320, 15660} || r.InvalidFences != 0 || r.ContextChanges != 0 || r.WriterMismatch != 0 || jointMissing(&r.Windows[0]) != [3]uint64{} {
					t.Fatal("complete long run lost evidence")
				}
			case "clock loss":
				if r.Dropped[jointClock] != 1 || r.InvalidFences != 1 || jointMissing(&r.Windows[0])[jointClock] != 1 {
					t.Fatal("missing callback evidence was not retained")
				}
			case "generation":
				if r.ContextChanges != 1 {
					t.Fatal("replacement generation was accepted")
				}
			case "writer key":
				if r.WriterMismatch == 0 {
					t.Fatal("replacement key was accepted")
				}
			}
		})
	}
}

func TestNativeOnlyDoesNotReadCrossClockBrackets(t *testing.T) {
	t.Setenv("MYGO_ACQUIRE_CLOCK", "qpc-native")
	t.Setenv("MYGO_ACQUIRE_OBSERVE", "boundary")
	s := &session{}
	if err := configureAcquisition(s); err != nil {
		t.Fatal(err)
	}
	b := &s.acquisition.Report.Bridge
	if b.Mode != "qpc-native" || b.Method != "native-qpc-v1" {
		t.Fatalf("unexpected method %q and mode %q", b.Method, b.Mode)
	}
	b.Bound, b.TID = true, 9
	e := AcquisitionEvent{NativeCalls: 1, QPCEnterOK: true, QPCReturnOK: true, QPCEnter: 100, QPCReturn: 200, TIDEnter: 9, TIDReturn: 9}
	bridgeCheck(b, &e)
	if !e.BridgeValid || b.ReadFailures != 0 || b.BeginRead != (BridgeRead{}) || b.EndRead != (BridgeRead{}) {
		t.Fatal("native evidence depends on a Go/QPC bracket")
	}
}
