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

func TestRealMeasurementRetainsTwelveMinutesInFixedBuckets(t *testing.T) {
	r := &Recorder{real: true}
	start := time.Now()
	r.Start(start)
	at := start
	for range 12 * 60 * 60 {
		r.record(Present, at, at, 0, true, 0)
		at = at.Add(16666 * time.Microsecond)
	}
	at = at.Add(200 * time.Millisecond)
	r.record(Present, at, at, 0, true, 0)
	at = at.Add(3 * time.Second)
	r.record(Present, at, at, 0, true, 0)
	r.Finish(at)
	got := r.Summary()
	present := got.Stages["present_s_ok"]
	if got.Overflow || present.Count != 43202 || present.Interval.Samples != 43201 ||
		present.Interval.AtLeast100MS != 2 || present.Interval.MaxMS != 3000 || present.Interval.P99MS != 16.75 {
		t.Fatalf("wrong bounded counts or timing: %+v", present)
	}
	for i := range r.series {
		if cap(r.series[i].Intervals) != 0 || cap(r.series[i].Cost) != 0 {
			t.Fatal("real measurement retained a raw interval list")
		}
	}
}

func TestRealMeasurementMarkCap(t *testing.T) {
	r := &Recorder{real: true}
	at := time.Now()
	r.Start(at)
	for range 200001 {
		r.record(View, at, at, 0, true, 0)
	}
	r.Finish(at)
	s := r.Summary()
	if !s.Overflow || s.Stages["view"].Count != 200000 {
		t.Fatalf("event cap was not fail-closed: %+v", s.Stages["view"])
	}
}
