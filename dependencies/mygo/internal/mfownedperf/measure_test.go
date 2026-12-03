package mfownedperf

import (
	"testing"
	"time"
)

func TestWarmPresentationCountsAndBound(t *testing.T) {
	r := newRecorder()
	start := time.Now()
	r.Start(start)
	r.record(Present, start.Add(-time.Millisecond), start, 0, true, 0)
	for i, ms := range []int{10, 20, 200, 212} {
		at := start.Add(time.Duration(ms) * time.Millisecond)
		r.record(Present, at.Add(-time.Millisecond), at, 0, i != 1, 0)
	}
	for i := range capacity + 1 {
		at := start.Add(time.Duration(i) * time.Microsecond)
		r.record(View, at, at, 0, true, 0)
	}
	r.Finish(start.Add(time.Second))
	r.record(Present, start, start.Add(time.Second), 0, true, 0)
	got := r.Summary()
	p := got.Stages["present_s_ok"]
	if !got.Overflow || got.Stages["view"].Count != capacity || p.Count != 3 || p.Failed != 1 || p.Interval.AtLeast100MS != 1 || p.Interval.P99MS != 190 {
		t.Fatalf("unexpected bounded measurement: %+v", got)
	}
}
