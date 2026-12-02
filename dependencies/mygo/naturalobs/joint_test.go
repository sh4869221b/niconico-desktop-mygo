package naturalobs

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"
)

func jcycle(j *jointRecorder, t int64, clock int64) {
	j.fence(100000+t, true)
	j.note(jointClock, clock)
	j.note(jointUI, 0)
	j.fence(100005+t, true)
}
func jwriter(j *jointRecorder, enter, ret int64, op int) {
	j.acquisition(AcquisitionEvent{Role: AcqWriter, Operation: op, Surface: 1, Generation: 1, QPCEnter: 100000 + enter, QPCReturn: 100000 + ret, QPCEnterOK: true, QPCReturnOK: true, BridgeValid: true})
}
func jointUIStop() *jointRecorder {
	j := newJoint(1000)
	for t := int64(0); t <= 880; t += 10 {
		jcycle(j, t, t*1000)
	}
	jwriter(j, 890, 1120, AcqAcquire)
	jwriter(j, 1121, 1122, AcqRelease)
	for t := int64(1130); t <= 1800; t += 10 {
		jcycle(j, t, t*1000)
	}
	return j
}
func jointClockStop() *jointRecorder {
	j := newJoint(1000)
	for t := int64(0); t <= 1800; t += 10 {
		v := t
		if t >= 900 && t <= 1120 {
			v = 890
		}
		jcycle(j, t, v*1000)
	}
	return j
}
func TestJointDistinguishesUIStopFromClockOnly(t *testing.T) {
	for _, tt := range []struct {
		j    *jointRecorder
		want string
	}{{jointUIStop(), "UI-host-frame-completion-gap-ge100ms"}, {jointClockStop(), "UI-completes-public-clock-not-advancing"}} {
		r := tt.j.finish()
		if r.WindowCount != 1 || JointAssessment(r, 0) != tt.want {
			t.Fatalf("%s: count=%d actual=%s post=%v pre=%v", tt.want, r.WindowCount, JointAssessment(r, 0), r.Windows[0].PostComplete, r.Windows[0].PreComplete)
		}
		if r.MeasurementQualified {
			t.Fatal("presentation qualification invented")
		}
	}
}
func TestJointNormalHasNoRetainedWindow(t *testing.T) {
	j := newJoint(1000)
	for q := int64(0); q < 2000; q += 10 {
		jcycle(j, q, q*1000)
	}
	if j.WindowCount != 0 {
		t.Fatal("normal trigger")
	}
}
func TestJointSequenceLossUnknown(t *testing.T) {
	r := jointClockStop().finish()
	w := &r.Windows[0]
	for i := 1; i < w.Count-1; i++ {
		if w.Events[i].Stream == jointUI {
			copy(w.Events[i:], w.Events[i+1:])
			w.Count--
			break
		}
	}
	if JointAssessment(r, 0) != "unknown" {
		t.Fatal("missing UI event accepted")
	}
}
func TestJointOverflowAndIncompleteUnknown(t *testing.T) {
	for _, mutate := range []func(*JointReport){func(r *JointReport) { r.PendingOverflow++ }, func(r *JointReport) { r.InvalidFences++ }, func(r *JointReport) { r.ContextChanges++ }, func(r *JointReport) { r.WriterMismatch++ }, func(r *JointReport) { r.Windows[0].Overflow++ }, func(r *JointReport) { r.Windows[0].PostComplete = false }, func(r *JointReport) { r.Windows[0].PreComplete = false }} {
		r := jointClockStop().finish()
		mutate(&r)
		if JointAssessment(r, 0) != "unknown" {
			t.Fatal("failure ignored")
		}
	}
	j := newJoint(1000)
	j.fence(100000, true)
	for i := 0; i < jointPending+1; i++ {
		j.note(jointUI, 0)
	}
	if j.PendingOverflow != 1 {
		t.Fatal("pending capacity")
	}
}
func TestJointInclusiveWriter100msAndFailedAcquire(t *testing.T) {
	for _, ticks := range []int64{99, 100} {
		j := newJoint(1000)
		for q := int64(0); q < 600; q += 10 {
			jcycle(j, q, q*1000)
		}
		jwriter(j, 600, 600+ticks, AcqAcquire)
		jwriter(j, 600+ticks, 600+ticks, AcqRelease)
		if (j.WindowCount > 0) != (ticks >= 100) {
			t.Fatalf("inclusive threshold %d count%d", ticks, j.WindowCount)
		}
	}
	j := newJoint(1000)
	j.acquisition(AcquisitionEvent{Role: AcqWriter, Operation: AcqAcquire, Surface: 1, Generation: 1, QPCEnter: 100000, QPCReturn: 100101, QPCEnterOK: true, QPCReturnOK: true, BridgeValid: true, HRESULT: 0x102})
	if j.writerOpen {
		t.Fatal("failed acquire never completed")
	}
}
func TestJointBroadBoundsRemainUnknown(t *testing.T) {
	r := jointClockStop().finish()
	for i := 0; i < r.Windows[0].Count; i++ {
		e := &r.Windows[0].Events[i]
		if e.Stream == jointUI {
			e.Lo -= 100
			e.Hi += 100
		}
	}
	if JointAssessment(r, 0) != "unknown" {
		t.Fatal("wide QPC interval passed")
	}
}
func TestJointNoHotAllocationAndFixedMemory(t *testing.T) {
	j := newJoint(1000)
	q := int64(100000)
	n := testing.AllocsPerRun(1000, func() { q++; j.fence(q, true); j.note(jointUI, 0); q++; j.fence(q, true) })
	if n != 0 {
		t.Fatal(n)
	}
	if unsafe.Sizeof(*j) > 192<<10 {
		t.Fatal("memory grew", unsafe.Sizeof(*j))
	}
}
func TestJointNoNewClockReadsOrWaits(t *testing.T) {
	// A returned acquisition fixture already contains its QPC samples. No platform
	// stamp/QPC callbacks may be invoked by the side channel.
	prior, priorQ := bridgeStampRead, bridgeQPCRead
	defer func() { bridgeStampRead, bridgeQPCRead = prior, priorQ }()
	bridgeStampRead = func(bool) bridgeStamp { t.Fatal("extra native stamp"); return bridgeStamp{} }
	bridgeQPCRead = func() (int64, bool) { t.Fatal("extra QPC"); return 0, false }
	jointUIStop()
	jointClockStop()
}
func TestJointDisabledAndPrerequisite(t *testing.T) {
	t.Setenv("MYGO_JOINT_SERIES", "0")
	s := &session{}
	if configureJoint(s) != nil || s.joint != nil {
		t.Fatal("default changed")
	}
	t.Setenv("MYGO_JOINT_SERIES", "1")
	if configureJoint(s) == nil {
		t.Fatal("missing existing QPC accepted")
	}
}
func TestJointAnonymousJSON(t *testing.T) {
	b, err := json.Marshal(jointUIStop().finish())
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"PID", "TID", "Nonce", "Surface", "URL", "origin", "epoch"} {
		if strings.Contains(string(b), s) {
			t.Fatalf("identity/raw-QPC in joint report %s", s)
		}
	}
}

func TestJointFractionalFrequencyDoesNotRound100msDown(t *testing.T) {
	for _, ticks := range []int64{100, 101} {
		j := newJoint(1003)
		for q := int64(0); q < 600; q += 10 {
			jcycle(j, q, q*1000)
		}
		jwriter(j, 600, 600+ticks, AcqAcquire)
		jwriter(j, 600+ticks, 600+ticks, AcqRelease)
		if (j.WindowCount > 0) != (ticks == 101) {
			t.Fatal("rounded inclusive threshold", ticks, j.WindowCount)
		}
	}
}
func TestJointHookUsesOnlySelectedExistingSource(t *testing.T) {
	s := &session{active: true, epoch: 7, host: 8, source: 9, currentHost: 8, media: 196000000, acquisition: &acquisitionState{}}
	s.acquisition.Report.Bridge.Mode = "qpc"
	s.acquisition.Report.Bridge.Frequency = 1000
	t.Setenv("MYGO_JOINT_SERIES", "1")
	if err := configureJoint(s); err != nil {
		t.Fatal(err)
	}
	e := AcquisitionEvent{Role: AcqReader, Operation: AcqAcquire, Host: 8, Source: 9, QPCEnter: 100000, QPCReturn: 100001, QPCEnterOK: true, QPCReturnOK: true, BridgeValid: true}
	other := e
	other.Source = 10
	jointAcquisition(s, other)
	if s.joint.origin != 0 {
		t.Fatal("cross-source join")
	}
	jointAcquisition(s, e)
	jointNote(s, jointUI, 0)
	jointNote(s, jointClock, 196000000)
	e.QPCEnter += 10
	e.QPCReturn += 10
	jointAcquisition(s, e)
	if s.joint.Sequences != [3]uint64{1, 0, 1} || s.joint.pendingCount != 0 {
		t.Fatal("hooks not related to fences")
	}
	s.epoch++
	jointAcquisition(s, e)
	if s.joint.ContextChanges == 0 {
		t.Fatal("epoch replacement hidden")
	}
}
func TestJointSyntheticWire(t *testing.T) {
	if path := os.Getenv("MYGO_JOINT_TEST_WIRE"); path != "" {
		r := map[string]JointReport{"UI-stop": jointUIStop().finish(), "clock-only": jointClockStop().finish()}
		bad := r["clock-only"]
		bad.Windows[0].Events[3].Seq += 9
		r["missing-event"] = bad
		bytes, err := json.MarshalIndent(r, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, bytes, 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestJointWideFenceIntervalTriggersButIsUnknown(t *testing.T) {
	j := newJoint(1000)
	for q := int64(0); q < 900; q += 10 {
		jcycle(j, q, q*1000)
	}
	// UI completion during a long Present has no new QPC stamp. Keep the
	// entire old-fence/new-fence range; do not invent its completion point.
	j.note(jointUI, 0)
	j.note(jointClock, 900000)
	j.fence(101120, true)
	for q := int64(1130); q < 1800; q += 10 {
		jcycle(j, q, q*1000)
	}
	r := j.finish()
	if r.WindowCount != 1 || JointAssessment(r, 0) != "unknown" {
		t.Fatal("broad interval promoted", r.WindowCount, JointAssessment(r, 0))
	}
}

func TestJointFinalExistingClockIdentityRequired(t *testing.T) {
	for _, stable := range []bool{false, true} {
		j := jointUIStop()
		s := &session{joint: j, acquisition: &acquisitionState{}}
		s.acquisition.Report.Bridge = BridgeReport{Bound: true, Frequency: 1000, EndFrequency: 1000}
		if !stable {
			s.acquisition.Report.Bridge.EndFrequency = 1001
		}
		r := jointFinish(s)
		if (JointAssessment(*r, 0) != "unknown") != stable {
			t.Fatal("frequency/lifetime validation not respected")
		}
	}
}
