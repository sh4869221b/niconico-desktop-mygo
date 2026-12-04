//go:build mygo_mf_stage_diag

package mfstage

import (
	"testing"
	"time"
)

func TestSuccessfulPresentHistogramAndStageOverlap(t *testing.T) {
	r := Start(1)
	t.Cleanup(func() { r.Stop() })
	if !r.BindRenderer(1) || BindEngine() != r {
		t.Fatal("failed to bind")
	}
	r.Picture(1920, 1080, 0)
	g := Geometry{WidthDIP: 1044, HeightDIP: 661, Danmaku: true, List: true, Follow: true}
	r.observe(1, 9*time.Second, true, false, g)
	r.record(row{Present, 2, 1000, 0})
	r.observe(2000, 10*time.Second, true, false, g)
	ms := int64(time.Millisecond)
	r.record(row{Present, ms, 2 * ms, 0})
	r.record(row{Present, 20 * ms, 21 * ms, 0})
	r.record(row{Present, 30 * ms, 31 * ms, 1})
	r.record(row{MFTransfer, 40 * ms, 220 * ms, 0})
	r.record(row{Present, 220 * ms, 221 * ms, 0})
	r.record(row{Present, 490 * ms, 491 * ms, 0})
	r.observe(800*ms, 210*time.Second, true, false, g)
	out := r.Stop()
	if !out.Complete || out.PresentIntervals.Samples != 3 || out.PresentIntervals.AtLeast100MS != 2 || out.PresentIntervals.P99MS != 270 || len(out.Gaps) != 2 {
		t.Fatalf("bad summary: %+v", out)
	}
	if !out.Gaps[0].Complete || out.Gaps[0].Parts["mf_transfer"].MaxNS != 180*ms {
		t.Fatalf("bad stage overlap: %+v", out.Gaps[0])
	}
}

func TestHistogramTailAndRetentionCap(t *testing.T) {
	var h histogram
	var r Recorder
	for i := range 20000 {
		h.add(17 * time.Millisecond)
		if i < 100 {
			a := int64(i) * int64(time.Second)
			r.keep(gap{StartNS: a, EndNS: a + int64(time.Duration(100+i)*time.Millisecond)})
		}
	}
	h.add(2 * time.Second)
	if h.count != 20001 || h.gaps != 1 || h.percentile(99) != 17 || r.gapCount != keptGaps {
		t.Fatal("denominator or retention changed")
	}
	for _, v := range r.gaps {
		if v.EndNS-v.StartNS < int64(184*time.Millisecond) {
			t.Fatal("shorter outlier displaced a longer gap")
		}
	}
}
