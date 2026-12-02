package naturalobs

import "encoding/json"

const nativeJointSchema = "mygo-joint-native-qpc-v1"

// Private fixed-capacity recorder. Sole owner is the already-bound UI pump.
// Timestamps are copied from existing acq3 native boundaries, never read here.
const jointHistory = 1024
const jointWindowEvents = 512
const jointWindows = 4
const jointPending = 32
const jointUI = 0
const jointWriter = 1
const jointClock = 2
const jointDone = 0
const jointBegin = 1
const jointEnd = 2

type JointEvent struct {
	Stream, Kind uint8
	Seq, Pair    uint64
	Lo, Hi       int64 // inclusive relative raw-QPC bounds, not point estimates
	Value        int64 // existing MediaUS only for public snapshot notifications
}
type JointWindow struct {
	Dropped                   [3]uint64
	Start, End                int64
	Reason                    string
	PreComplete, PostComplete bool
	Overflow                  uint64
	Count                     int
	Events                    [jointWindowEvents]JointEvent
}
type JointReport struct {
	Dropped, Unresolved                                                                                                     [3]uint64
	Schema, ClockScope                                                                                                      string
	Enabled                                                                                                                 bool
	Hz, OriginFromBridge                                                                                                    int64
	Capacity, PendingCapacity, WindowCapacity, WindowEventCapacity                                                          int
	Sequences                                                                                                               [3]uint64
	Overflow, PendingOverflow, InvalidFences, ContextChanges, WriterMismatch, UnresolvedTail, PreAnchor, HistoryOverwritten uint64
	WindowCount                                                                                                             int
	Windows                                                                                                                 [jointWindows]JointWindow
	// No old coverage/adoption result is changed by this independent side channel.
	MeasurementQualified bool
}
type jointRecorder struct {
	JointReport
	history           [jointHistory]JointEvent
	head, count       int
	pending           [jointPending]JointEvent
	pendingCount      int
	origin, last      int64 // private absolute raw QPC, never serialized
	epoch             int64
	lastUI, lastClock JointEvent
	haveUI, haveClock bool
	clockStart        JointEvent
	writerStart       JointEvent
	writerSurface     uint64
	writerGeneration  int64
	writerOpen        bool
	context           jointContext
	writerKey         uint64
	pair              uint64
	active            int
	first             int64
}

func newJoint(hz int64) *jointRecorder {
	return &jointRecorder{JointReport: JointReport{Enabled: true, Schema: "mygo-joint-qpc-bounds-v1", ClockScope: "existing native QPC fences; UI completion and public clock publication are bounded notifications, not new clock reads", Hz: hz, Capacity: jointHistory, PendingCapacity: jointPending, WindowCapacity: jointWindows, WindowEventCapacity: jointWindowEvents}, active: -1}
}
func (j *jointRecorder) note(stream uint8, value int64) {
	if stream > jointClock {
		return
	}
	j.Sequences[stream]++
	if j.origin == 0 {
		j.PreAnchor++
		return
	}
	e := JointEvent{Stream: stream, Seq: j.Sequences[stream], Lo: j.last - j.origin, Hi: -1, Value: value}
	if j.pendingCount == len(j.pending) {
		j.PendingOverflow++
		j.Dropped[stream]++
		return
	}
	j.pending[j.pendingCount] = e
	j.pendingCount++
}

type jointContext struct {
	epoch, host, source, arm, generation int64
}

func (j *jointRecorder) acceptContext(c jointContext) bool {
	if c.epoch <= 0 || c.host <= 0 || c.source <= 0 || c.arm <= 0 || c.generation <= 0 {
		j.ContextChanges++
		return false
	}
	if j.context == (jointContext{}) {
		j.context = c
	}
	if c != j.context {
		j.ContextChanges++
		return false
	}
	return true
}

func (j *jointRecorder) directNote(stream uint8, value, q int64, ok bool) {
	if !ok || q <= 0 || q < j.last {
		j.Sequences[stream]++
		j.Dropped[stream]++
		j.InvalidFences++
		return
	}
	j.fence(q, true)
	j.Sequences[stream]++
	at := q - j.origin
	j.emit(JointEvent{Stream: stream, Seq: j.Sequences[stream], Lo: at, Hi: at, Value: value})
}

func (j *jointRecorder) fence(q int64, ok bool) {
	if !ok || q <= 0 || (j.last > 0 && q < j.last) {
		j.InvalidFences++
		return
	}
	if j.origin == 0 {
		j.origin = q
		j.first = 0
	}
	j.last = q
	for i := 0; i < j.pendingCount; i++ {
		e := j.pending[i]
		e.Hi = q - j.origin
		j.emit(e)
	}
	j.pendingCount = 0
	if j.active >= 0 && q-j.origin >= j.Windows[j.active].End+j.Hz/20 {
		j.Windows[j.active].PostComplete = true
		j.active = -1
	}
}
func (j *jointRecorder) emit(e JointEvent) {
	// Existing single-thread event order is kept; overlapping bounds are allowed.
	if j.active >= 0 {
		w := &j.Windows[j.active]
		if e.Lo <= w.End+j.Hz/20 {
			if w.Count < len(w.Events) {
				w.Events[w.Count] = e
				w.Count++
			} else {
				w.Overflow++
				w.Dropped[e.Stream]++
			}
		}
	}
	j.history[j.head] = e
	j.head = (j.head + 1) % len(j.history)
	if j.count < len(j.history) {
		j.count++
	} else {
		j.HistoryOverwritten++
	}
	if (e.Hi-e.Lo)*10 >= j.Hz {
		j.trigger(e.Hi, "QPC-notification-bound-ge100ms-ambiguous")
	}
	switch e.Stream {
	case jointUI:
		if j.haveUI && (e.Lo-j.lastUI.Hi)*10 >= j.Hz {
			j.trigger(e.Hi, "UI-completion-gap-lower-bound-ge100ms")
		}
		j.lastUI = e
		j.haveUI = true
	case jointClock:
		if !j.haveClock || e.Value != j.lastClock.Value {
			j.clockStart = e
		}
		if j.haveClock && e.Value == j.lastClock.Value && (e.Lo-j.clockStart.Hi)*10 >= j.Hz {
			j.trigger(e.Hi, "public-clock-unchanged-lower-bound-ge100ms")
		}
		j.lastClock = e
		j.haveClock = true
	}
}
func (j *jointRecorder) exact(kind uint8, pair uint64, q int64) JointEvent {
	j.Sequences[jointWriter]++
	e := JointEvent{Stream: jointWriter, Kind: kind, Pair: pair, Seq: j.Sequences[jointWriter], Lo: q - j.origin, Hi: q - j.origin}
	j.emit(e)
	return e
}
func (j *jointRecorder) acquisition(e AcquisitionEvent) {
	if !e.BridgeValid {
		j.InvalidFences++
		return
	}
	j.fence(e.QPCEnter, e.QPCEnterOK)
	if e.Role == AcqWriter && e.Operation == AcqAcquire {
		if j.writerOpen {
			j.WriterMismatch++
		}
		j.pair++
		j.writerOpen = true
		j.writerSurface = e.Surface
		j.writerGeneration = e.Generation
		j.writerKey = e.Key
		j.writerStart = j.exact(jointBegin, j.pair, e.QPCEnter)
	}
	j.fence(e.QPCReturn, e.QPCReturnOK)
	if e.Role == AcqWriter && ((e.Operation == AcqAcquire && e.HRESULT != 0) || e.Operation == AcqRelease) {
		if !j.writerOpen || e.Surface != j.writerSurface || e.Generation != j.writerGeneration || j.Schema == nativeJointSchema && e.Key != j.writerKey {
			j.WriterMismatch++
			return
		}
		j.exact(jointEnd, j.pair, e.QPCReturn)
		if (e.QPCReturn-j.origin-j.writerStart.Lo)*10 >= j.Hz {
			j.trigger(e.QPCReturn-j.origin, "writer-handoff-ge100ms")
		}
		j.writerOpen = false
	}
}
func (j *jointRecorder) trigger(at int64, reason string) {
	if j.active >= 0 {
		return
	}
	if j.WindowCount == len(j.Windows) {
		j.Overflow++
		return
	}
	w := &j.Windows[j.WindowCount]
	j.active = j.WindowCount
	j.WindowCount++
	w.Start, w.End, w.Reason = at-j.Hz/2, at+j.Hz/2, reason
	oldest := (j.head - j.count + len(j.history)) % len(j.history)
	w.PreComplete = w.Start >= j.first && j.count > 0 && j.history[oldest].Hi <= w.Start
	// One prior witness per stream plus the requested bounded interval.
	var prev [3]JointEvent
	var have [3]bool
	for i := 0; i < j.count; i++ {
		e := j.history[(oldest+i)%len(j.history)]
		if e.Hi < w.Start {
			prev[e.Stream] = e
			have[e.Stream] = true
		}
	}
	// Prior witness order is irrelevant across streams; within-stream seq is exact.
	for i := range prev {
		if have[i] {
			w.Events[w.Count] = prev[i]
			w.Count++
		}
	}
	for i := 0; i < j.count; i++ {
		e := j.history[(oldest+i)%len(j.history)]
		if e.Hi >= w.Start {
			if w.Count < len(w.Events) {
				w.Events[w.Count] = e
				w.Count++
			} else {
				w.Overflow++
				w.Dropped[e.Stream]++
			}
		}
	}
}
func (j *jointRecorder) finish() JointReport {
	j.UnresolvedTail = uint64(j.pendingCount)
	for i := 0; i < j.pendingCount; i++ {
		j.Unresolved[j.pending[i].Stream]++
	}
	if j.writerOpen {
		j.WriterMismatch++
	}
	return j.JointReport
}

// JointAssessment concerns application callbacks only, never pixels/scanout/audio.
func JointAssessment(r JointReport, index int) string {
	if index < 0 || index >= r.WindowCount || r.Hz <= 0 {
		return "unknown"
	}
	w := &r.Windows[index]
	if !w.PreComplete || !w.PostComplete || w.Overflow > 0 || r.Overflow > 0 || r.PendingOverflow > 0 || r.InvalidFences > 0 || r.ContextChanges > 0 || r.WriterMismatch > 0 {
		return "unknown"
	}
	var previous [3]JointEvent
	var have [3]bool
	uiGap, clockStall := false, false
	uiContinuous := true
	uiCount := 0
	var uiFirst, uiLast JointEvent
	var clockFirst JointEvent
	for i := 0; i < w.Count; i++ {
		e := w.Events[i]
		if e.Stream > jointClock || e.Hi < e.Lo {
			return "unknown"
		}
		p := previous[e.Stream]
		if have[e.Stream] && (e.Seq != p.Seq+1 || e.Lo < p.Lo || e.Hi < p.Hi) {
			return "unknown"
		}
		if e.Stream == jointUI {
			if uiCount == 0 {
				uiFirst = e
			}
			uiLast = e
			uiCount++
			if have[jointUI] {
				uiGap = uiGap || (e.Lo-p.Hi)*10 >= r.Hz
				uiContinuous = uiContinuous && (e.Hi-p.Lo)*10 < r.Hz
			}
		}
		if e.Stream == jointClock {
			if !have[jointClock] || e.Value != p.Value {
				clockFirst = e
			}
			if have[jointClock] && e.Value == p.Value && (e.Lo-clockFirst.Hi)*10 >= r.Hz {
				clockStall = true
			}
		}
		previous[e.Stream] = e
		have[e.Stream] = true
	}
	if uiGap {
		return "UI-host-frame-completion-gap-ge100ms"
	}
	if clockStall && uiCount >= 3 && uiContinuous && uiFirst.Hi <= w.Start && uiLast.Lo >= w.End {
		return "UI-completes-public-clock-not-advancing"
	}
	return "unknown"
}

func jointMissing(w *JointWindow) (out [3]uint64) {
	var seq [3]uint64
	var have [3]bool
	for i := 0; i < w.Count; i++ {
		e := w.Events[i]
		if have[e.Stream] && e.Seq > seq[e.Stream]+1 {
			out[e.Stream] += e.Seq - seq[e.Stream] - 1
		}
		seq[e.Stream] = e.Seq
		have[e.Stream] = true
	}
	return
}
func (r JointReport) MarshalJSON() ([]byte, error) {
	type window struct {
		Start, End                int64
		Reason, Assessment        string
		PreComplete, PostComplete bool
		Overflow                  uint64
		Dropped                   [3]uint64
		Missing                   [3]uint64
		Events                    []JointEvent
	}
	views := make([]window, 0, r.WindowCount)
	for i := 0; i < r.WindowCount; i++ {
		w := &r.Windows[i]
		views = append(views, window{w.Start, w.End, w.Reason, JointAssessment(r, i), w.PreComplete, w.PostComplete, w.Overflow, w.Dropped, jointMissing(w), w.Events[:w.Count]})
	}
	return json.Marshal(struct {
		Schema, ClockScope                                                                                      string
		Enabled                                                                                                 bool
		Hz, OriginFromBridge                                                                                    int64
		Capacity, PendingCapacity, WindowCapacity, WindowEventCapacity                                          int
		Sequences, Dropped, Unresolved                                                                          [3]uint64
		Overflow, PendingOverflow, InvalidFences, ContextChanges, WriterMismatch, PreAnchor, HistoryOverwritten uint64
		Windows                                                                                                 []window
		MeasurementQualified                                                                                    bool
	}{r.Schema, r.ClockScope, r.Enabled, r.Hz, r.OriginFromBridge, r.Capacity, r.PendingCapacity, r.WindowCapacity, r.WindowEventCapacity, r.Sequences, r.Dropped, r.Unresolved, r.Overflow, r.PendingOverflow, r.InvalidFences, r.ContextChanges, r.WriterMismatch, r.PreAnchor, r.HistoryOverwritten, views, false})
}
