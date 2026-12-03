//go:build mygo_mf_stall_observer

package mfstall

import (
	"encoding/json"
	"testing"
	"time"
)

func TestGuestLongFullDenominatorsWithoutObserverLoss(t *testing.T) {
	r := StartGuest()
	if r == nil {
		t.Fatal("observer already active")
	}
	defer r.FinishGuest()
	NewVideoSurface(1, 30)
	BeginReader(21, 30).End(0)
	FirstPicture(1)
	const hz = 60
	const warmFrames = 10 * 60 * hz
	ms := int64(time.Millisecond)
	for i := range 13 * 60 * hz {
		position := time.Duration(i) * time.Second / hz
		at := int64(2*time.Second + position)
		r.observePlaybackAt(at, position, true, false)
		if r.phase == guestEnded {
			continue
		}
		phase := r.phase
		r.recordPhase(phase, View, 0, at, at+5*ms, 0, false, 0)
		r.recordPhase(phase, Overlay, 0, at+5*ms, at+5*ms, 0, false, 0)
		r.recordPhase(phase, Present, 0, at+6*ms, at+6*ms, 0, false, 0)
		r.recordPhase(phase, Tick, 1, at+ms, at+2*ms, 0, false, 0)
		pts := int64(position / (100 * time.Nanosecond))
		if i == 7*60*hz {
			pts -= 1200000
		}
		m := &r.meters[phase]
		m.frameCandidate(at+ms, pts)
		m.addActivity(at, DanmakuCounts{Passes: 1, CuesActivated: 2, Labels: 7})
		w := Writer{r: r, phase: phase, seen: (1 << boundaries) - 1, event: WriterEvent{Engine: 1, Resource: 30, StartNS: at + 2*ms,
			AtNS: [boundaries]int64{at + 2*ms, at + 2*ms, at + 3*ms, at + 3*ms, at + 3*ms}}}
		w.endAt(at + 3*ms)
	}
	out := r.FinishGuest()
	m := out.Warm
	for _, stage := range []string{"native-view", "overlay-scene", "dxgi-present", "mf-tick"} {
		count := m.Stages[stage]
		if count.Calls != warmFrames || count.Histogram.Bins[0] != warmFrames {
			t.Fatalf("%s lost a sample: %+v", stage, count)
		}
	}
	active, labels := 0, 0
	for _, w := range m.Activity {
		active += w.Counts.CuesActivated
		labels += w.Counts.Labels
	}
	if m.WriterAttempts != warmFrames || m.WriterBins[2].Bins[0] != warmFrames ||
		m.Clock.Confirmed != warmFrames || m.Clock.Advances != warmFrames-1 || m.Buffer.ClockViews != warmFrames ||
		m.ActivityOmitted != 0 || m.WriterOmitted != 0 || m.EventOmitted != 0 || m.ClockOmitted != 0 || m.Buffer.Omitted != 0 ||
		m.Frames.Fresh != warmFrames || m.Frames.Compared != warmFrames || m.Frames.Behind.Bins[3] != 1 ||
		active != warmFrames*2 || labels != warmFrames*7 || out.WarmExit.PositionMS != 720000 ||
		out.LeadIn.Stages["mf-tick"].Calls != 120*hz {
		t.Fatalf("incomplete long-run denominators: writer=%d clock=%+v buffer=%+v frames=%+v active=%d labels=%d",
			m.WriterAttempts, m.Clock, m.Buffer, m.Frames, active, labels)
	}
}

func TestLongObserverSeparatesSampledBufferBoundsAndCaps(t *testing.T) {
	m := phaseMeter{activity: new([activitySeconds]DanmakuCounts)}
	ns := int64(time.Second)
	for i := range keptIntervals + 3 {
		at := int64(2+4*i) * ns
		m.observeBuffer(at, false)
		m.observeBuffer(at+ns, true)
		m.observeBuffer(at+2*ns, true)
		m.observeBuffer(at+3*ns, false)
	}
	report := m.bufferReport()
	if len(report.Intervals) != keptIntervals || report.Omitted != 3 ||
		report.PossibleNS != 3*ns*int64(keptIntervals+3) || report.ObservedNS != ns*int64(keptIntervals+3) ||
		report.BufferedViews != 2*(keptIntervals+3) || report.Intervals[0].PossibleFromNS != 2*ns ||
		report.Intervals[0].FirstSeenNS != 3*ns || report.Intervals[0].LastSeenNS != 4*ns || report.Intervals[0].ToNS != 5*ns {
		t.Fatalf("wrong sampled bounds or cap: %d %+v", report.Omitted, report.Intervals[0])
	}
	m.addActivity(719*ns, DanmakuCounts{BatchesInstalled: 1, RowsInstalled: 12})
	m.addActivity(720*ns, DanmakuCounts{Passes: 3, CuesActivated: 4})
	m.addActivity(721*ns, DanmakuCounts{Passes: 1, CuesActivated: 1})
	d := m.nearDanmaku(720*ns, 721*ns)
	if d == nil || d.Start.Counts.RowsInstalled != 12 || d.End.Counts.CuesActivated != 1 {
		t.Fatalf("wrong adjacent aggregation: %+v", d)
	}
	m.addActivity(activitySeconds*ns, DanmakuCounts{Labels: 555})
	if m.activityOmitted != 1 || m.nearDanmaku(720*ns, 721*ns) != nil {
		t.Fatal("an incomplete activity window was admitted")
	}
	encoded, err := json.Marshal(m.phaseReport())
	if err != nil || len(encoded) > 100000 {
		t.Fatalf("report escaped the expected bound: %d %v", len(encoded), err)
	}
}

func TestGuestLongLeavesBufferedOrStalePTSUnclassified(t *testing.T) {
	r := StartGuest()
	if r == nil {
		t.Fatal("observer already active")
	}
	defer r.FinishGuest()
	NewVideoSurface(1, 1)
	FirstPicture(1)
	ns := int64(time.Second)
	r.observePlaybackAt(3*ns, WarmStart-time.Second, true, true)
	r.observePlaybackAt(4*ns, WarmStart, true, true)
	m := &r.meters[guestWarm]
	pts := WarmStart.Milliseconds() * 10000
	m.frameCandidate(4*ns, pts)
	r.observePlaybackAt(5*ns, WarmStart+time.Second, true, false)
	m.frameCandidate(5*ns+int64(60*time.Millisecond), pts)
	m.frameCandidate(5*ns+int64(time.Millisecond), -1)
	r.observePlaybackAt(6*ns, WarmEnd, true, false)
	result := r.FinishGuest()
	if len(result.LeadIn.Buffer.Intervals) != 1 || !result.LeadIn.Buffer.Intervals[0].Boundary ||
		len(result.Warm.Buffer.Intervals) != 1 || result.Warm.Buffer.Intervals[0].Boundary ||
		result.Warm.Frames.Fresh != 3 || result.Warm.Frames.Unknown != 3 || result.Warm.Frames.Compared != 0 {
		t.Fatal("buffering, stale clock or unavailable PTS on the boundary was admitted")
	}
}

func TestGuestLongSteadyRecordsWithoutPerFrameAllocations(t *testing.T) {
	r := StartGuest()
	if r == nil {
		t.Fatal("observer already active")
	}
	defer r.FinishGuest()
	NewVideoSurface(1, 1)
	FirstPicture(1)
	ms := int64(time.Millisecond)
	at := 3 * int64(time.Second)
	r.observePlaybackAt(at, WarmStart, true, false)
	m := &r.meters[guestWarm]
	pos := WarmStart
	n := testing.AllocsPerRun(100, func() {
		at += 16 * ms
		pos += 16 * time.Millisecond
		r.observePlaybackAt(at, pos, true, false)
		m.frameCandidate(at+ms, pos.Milliseconds()*10000)
		m.addActivity(at, DanmakuCounts{Passes: 1, Labels: 5})
		r.recordPhase(guestWarm, View, 0, at, at+ms, 0, false, 0)
	})
	if n != 0 {
		t.Fatalf("steady collection allocated %.1f times per frame", n)
	}
}
