//go:build mygo_frameserver

package video

import (
	"math"
	"testing"
	"time"
)

func TestFrameServerStartClockProbeClassifiesMotionAndFixedOffset(t *testing.T) {
	start := mfStart{phase: startPaused, seekGeneration: 2, seekBefore: 8}
	original := start
	notice := mfStartClockNotice{revision: 12, seeked: 9}
	var p mfStartClockProbe
	for i, sample := range []struct {
		clock float64
		pts   int64
	}{
		{0.033, 0},
		{0.033, 0},       // fixed, clock ahead, valid PTS
		{0.066, 0},       // clock increases, frame stays
		{0.066, 500_000}, // frame increases, clock stays
		{0.050, 0},       // clock and frame move backwards
	} {
		now := time.Unix(0, 0).Add(time.Duration(i) * mfStartClockProbeInterval)
		if !p.begin(now) {
			t.Fatal("missed a due sample")
		}
		p.before = notice
		p.observe(&start, notice, sample.clock, sample.pts)
		if p.begin(now.Add(mfStartClockProbeInterval - time.Nanosecond)) {
			t.Fatal("sampled between intervals")
		}
	}

	want := map[string]uint32{
		"clock_samples": 5, "clock_pairs": 4,
		"clock_ahead_pts_ok": 5, "clock_unchanged_ahead_pts_ok": 2,
		"clock_forward": 1, "clock_backward": 1, "clock_unchanged": 2,
		"clock_pts_forward": 1, "clock_pts_backward": 1, "clock_pts_unchanged": 2,
		"clock_changed_pts_fixed": 1, "clock_fixed_pts_changed": 1,
	}
	p.flush(start.seekGeneration, func(stage string, generation, count uint32) {
		if generation != 2 || want[stage] != count {
			t.Errorf("unexpected generation %d, %s = %d", generation, stage, count)
		}
		delete(want, stage)
	})
	if len(want) != 0 {
		t.Errorf("unreported counters: %v", want)
	}
	if p != (mfStartClockProbe{}) || start != original {
		t.Fatal("flush retained a sample or diagnostics changed startup state")
	}
}

func TestFrameServerStartClockProbeExcludesUncertainPairs(t *testing.T) {
	start := mfStart{phase: startPaused, seekGeneration: 1, seekBefore: 8}
	beforeSeeked := mfStartClockNotice{revision: 10, seeked: 8}
	afterSeeked := mfStartClockNotice{revision: 11, seeked: 9}
	afterPause := mfStartClockNotice{revision: 12, seeked: 9}
	var p mfStartClockProbe
	sample := func(before, after mfStartClockNotice, clock float64, pts int64) {
		p.before = before
		p.observe(&start, after, clock, pts)
	}

	sample(beforeSeeked, beforeSeeked, 0.033, 0)
	sample(beforeSeeked, afterSeeked, 0.033, 0)
	sample(afterSeeked, afterSeeked, 0.033, 0)
	sample(afterPause, afterPause, 0.066, 0)
	if p.counts[clockBeforeSeeked] != 1 || p.counts[clockAcrossNotification] != 1 ||
		p.counts[clockPairsSplitByNotification] != 1 || p.counts[clockPairs] != 0 {
		t.Fatalf("compared a clock sample across a notification: %v", p.counts)
	}

	start.phase = startPreroll
	sample(afterPause, afterPause, 0.066, 0)
	start.phase = startPaused
	sample(afterPause, afterPause, 0.033, 0)
	sample(afterPause, afterPause, math.NaN(), 0)
	sample(afterPause, afterPause, 0.033, 0)
	sample(afterPause, afterPause, 0.033, -1)
	sample(afterPause, afterPause, 0.033, 0)
	if p.counts[clockAcrossPauseCall] != 1 || p.counts[clockInvalid] != 1 ||
		p.counts[clockInvalidPTS] != 1 || p.counts[clockPairs] != 0 {
		t.Fatalf("compared an invalid clock or across the preroll Pause: %v", p.counts)
	}

	p.flush(1, func(string, uint32, uint32) {})
	start.beginSeek(afterPause.seeked)
	nextSeeked := mfStartClockNotice{revision: 13, seeked: 10}
	sample(nextSeeked, nextSeeked, 0.050, 0)
	if !p.havePrev || p.counts[clockPairs] != 0 {
		t.Fatal("compared an isolated sample with the previous seek generation")
	}
}

func TestFrameServerStartClockProbeSamplingDoesNotAllocate(t *testing.T) {
	start := mfStart{phase: startPaused}
	now := time.Unix(0, 0)
	notice := mfStartClockNotice{revision: 1}
	allocs := testing.AllocsPerRun(100, func() {
		var p mfStartClockProbe
		p.begin(now)
		p.before = notice
		p.observe(&start, notice, 0.033, 0)
		p.begin(now.Add(mfStartClockProbeInterval))
		p.before = notice
		p.observe(&start, notice, 0.034, 0)
	})
	if allocs != 0 {
		t.Fatalf("sampling allocated %g times per run", allocs)
	}
}
