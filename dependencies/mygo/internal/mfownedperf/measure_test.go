package mfownedperf

import (
	"testing"
	"time"
)

func TestWarmStagesAndByteCounts(t *testing.T) {
	r := newRecorder(true)
	origin := time.Now()
	r.record(Present, origin, origin, 0, true, 0)
	start := origin.Add(time.Second)
	r.Start(start)
	r.record(Readback, origin, start, 40, true, 0)
	for i, ms := range []int{10, 20, 190, 220} {
		at := start.Add(time.Duration(ms) * time.Millisecond)
		r.record(Present, at.Add(-time.Millisecond), at, 0, i != 1, 0)
		r.record(Readback, at.Add(-2*time.Millisecond), at, 8_294_400, true, 0)
		r.record(Transfer, at, at, 0, true, int64(i/2))
	}
	r.Finish(start.Add(2 * time.Second))
	r.record(Present, start, r.end, 0, true, 0)
	out := r.Summary()
	p := out.Stages["present_s_ok"]
	if p.Count != 3 || p.Failed != 1 || p.Interval.Samples != 2 || p.Interval.P95MS != 180 || p.Interval.P99MS != 180 || p.Interval.AtLeast100MS != 1 || p.Call.MaxMS != 1 {
		t.Fatalf("unexpected Present statistics: %+v", p)
	}
	rb := out.Stages["readback"]
	if rb.Count != 4 || rb.Bytes != 4*8_294_400 || rb.MBPerSec != 16.5888 || rb.Call.MaxMS != 2 || out.DuplicatePTS != 2 {
		t.Fatalf("unexpected readback or PTS statistics: %+v, duplicates=%d", rb, out.DuplicatePTS)
	}
}

func TestReportOverflowAndBackwardsPTS(t *testing.T) {
	r := newRecorder(true)
	start := time.Now()
	r.Start(start)
	for i := range capacity + 10 {
		at := start.Add(time.Duration(i) * time.Millisecond)
		r.record(Transfer, at, at, 0, true, -int64(i))
	}
	r.Finish(start.Add(5 * time.Second))
	out := r.Summary()
	if !out.Overflow || out.Stages["mf_transfer"].Count != capacity || out.RewoundPTS != capacity-1 {
		t.Fatalf("uncapped or accepted backwards clock: %+v", out)
	}
}

func TestRetainedVideoCountsOnlyOnceAndExcludesUploads(t *testing.T) {
	r := newRecorder(true)
	r.bitmapID = 7
	if !r.markUpload(7, 12) || r.markReuse(7, 12) {
		t.Fatal("an upload was counted as reuse during the same renderer frame")
	}
	if r.markReuse(8, 13) || !r.markReuse(7, 13) || r.markReuse(7, 13) {
		t.Fatal("reuse accepted a different image, missed the current image, or counted two binds")
	}
}
