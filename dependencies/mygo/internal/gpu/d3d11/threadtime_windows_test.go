//go:build mygo_mf_threadtime

package d3d11

import (
	"runtime"
	"testing"
	"time"
)

func TestThreadTimeGapValidation(t *testing.T) {
	base := threadSample{id: 1, creation: 1, qpc: 100, user: 10, kernel: 20}
	entry, end := base, base
	entry.qpc, entry.user = 180, 12
	end.qpc, end.user, end.kernel = 200, 15, 24
	r := threadTiming{hz: 1000, previous: base}
	r.record(entry, end, true)
	if r.count != 1 || r.gaps[0].GapCPU == nil || *r.gaps[0].GapCPU != (cpuDelta{5, 4}) || *r.gaps[0].PresentCPU != (cpuDelta{3, 4}) {
		t.Fatalf("wrong correlated gap: %+v", r.gaps[0])
	}
	for _, wrong := range []threadSample{{}, {id: 2, creation: 1, qpc: 180}, {id: 1, creation: 2, qpc: 180}, {id: 1, creation: 1, qpc: 180, user: 1}} {
		r = threadTiming{hz: 1000, previous: base}
		r.record(wrong, end, true)
		if r.count != 1 || r.gaps[0].GapCPU != nil || r.gaps[0].PresentCPU != nil {
			t.Fatal("invalid sample gave CPU evidence")
		}
	}
	r = threadTiming{hz: 1000}
	for i := int64(1); i <= 40; i++ {
		end.qpc = i * 100
		r.record(end, end, true)
	}
	if r.count != 39 || r.kept != 32 {
		t.Fatal("outlier cap failed")
	}
}

func TestThreadTimeCPUAndWaitControls(t *testing.T) {
	// Only the standalone calibration pins a test goroutine. The renderer
	// uses its existing UI thread and never changes scheduling.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	a := sampleThread()
	time.Sleep(300 * time.Millisecond)
	b := sampleThread()
	until := time.Now().Add(300 * time.Millisecond)
	for time.Now().Before(until) {
	}
	c := sampleThread()
	idle, busy := threadDelta(a, b), threadDelta(b, c)
	if idle == nil || busy == nil || busy.User100ns+busy.Kernel100ns <= idle.User100ns+idle.Kernel100ns+500000 {
		t.Fatalf("CPU versus wait control unresolved: idle=%v busy=%v", idle, busy)
	}
	t.Logf("sleep CPU=%+v busy CPU=%+v (100 ns units), max sample ticks=%d", *idle, *busy, max(a.cost, b.cost, c.cost))
}

func TestThreadTimeNativeSizeEvidence(t *testing.T) {
	high := [2]uint32{1920, 1080}
	var d nativeSizeEvidence
	if d.stable() != nil {
		t.Fatal("no native evidence")
	}
	d.observe(high)
	d.observe(high)
	if got := d.stable(); got == nil || *got != high {
		t.Fatal("missing stable native size")
	}
	d.observe([2]uint32{640, 480})
	d.observe(high)
	if !d.Changed || d.stable() != nil {
		t.Fatal("size change was lost")
	}
	d = nativeSizeEvidence{}
	d.observe([2]uint32{})
	d.observe(high)
	if !d.Missing || d.stable() != nil {
		t.Fatal("missing observation was lost")
	}
}
