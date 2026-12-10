package main

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

type avTimeMark struct {
	qpc     int64
	mediaMS float64
	spanMS  float64
}

type avPair struct {
	mediaMS, deltaMS, spanMS float64
	presentQPC, toneQPC      int64
}

// A tone is assigned only if both sides have exactly one eligible partner
// within the sub-second search window. Missing/duplicate observations remain
// visible. A periodic marker measures phase around the declared fixture offset;
// it cannot distinguish a shift by a whole marker period.
func pairFixtureAV(frames []avTimeMark, tones []int64, expectedMS float64) []avPair {
	frameChoices := make([]int, len(frames))
	toneChoices := make([]int, len(tones))
	partners := make([]int, len(frames))
	for i, frame := range frames {
		for j, tone := range tones {
			delta := float64(tone-frame.qpc) / 10_000
			if delta >= expectedMS-450 && delta <= expectedMS+450 {
				frameChoices[i]++
				toneChoices[j]++
				partners[i] = j
			}
		}
	}
	var pairs []avPair
	for i, f := range frames {
		if j := partners[i]; frameChoices[i] == 1 && toneChoices[j] == 1 {
			pairs = append(pairs, avPair{f.mediaMS, float64(tones[j]-f.qpc) / 10_000, f.spanMS, f.qpc, tones[j]})
		}
	}
	return pairs
}

func TestFixtureAVPairsQPCOffsetAndLeavesAmbiguousEventsUnpaired(t *testing.T) {
	frames := []avTimeMark{{30_000_000, 3000, 4}, {40_000_000, 4000, 2}, {50_000_000, 5000, 0}, {60_000_000, 6000, 0}}
	tones := []int64{32_510_000, 42_450_000, 52_400_000, 52_700_000}
	got := pairFixtureAV(frames, tones, 250)
	if len(got) != 2 || got[0] != (avPair{3000, 251, 4, 30_000_000, 32_510_000}) || got[1] != (avPair{4000, 245, 2, 40_000_000, 42_450_000}) {
		t.Fatalf("incorrect QPC pairing: %+v", got)
	}
	got = pairFixtureAV([]avTimeMark{{30_000_000, 177000, 0}}, []int64{29_900_000}, 0)
	if len(got) != 1 || got[0] != (avPair{177000, -10, 0, 30_000_000, 29_900_000}) {
		t.Fatalf("lost signed boundary-seek offset: %+v", got)
	}
}

type avPresent struct {
	image, version uint64
	at             time.Duration
	before, after  int64
	flash          bool
}

type avPresentPhase struct {
	name     string
	lo, hi   time.Duration
	minimum  int
	postSeek bool
}

func (p avPresentPhase) includes(frame avPresent, seek int64) bool {
	return frame.at >= p.lo && frame.at < p.hi && (seek > 0 && frame.before >= seek) == p.postSeek
}

type avPresentStats struct {
	markers               []avTimeMark
	count, intervals, bad int
	mean, worst, maxCall  float64
}

func summarizeFixturePresents(frames []avPresent, phase avPresentPhase, seek int64) avPresentStats {
	var s avPresentStats
	previous, pulse := int64(0), int64(-1)
	for _, f := range frames {
		if !phase.includes(f, seek) {
			continue
		}
		if f.before <= 0 || f.after < f.before || f.after <= previous {
			s.bad++
			continue
		}
		s.count++
		if previous > 0 {
			gap := float64(f.after-previous) / 10_000
			s.mean += gap
			s.worst = max(s.worst, gap)
			s.intervals++
		}
		previous = f.after
		span := float64(f.after-f.before) / 10_000
		s.maxCall = max(s.maxCall, span)
		second := (f.at + 500*time.Millisecond) / time.Second
		if f.flash && int64(second) != pulse {
			pulse = int64(second)
			s.markers = append(s.markers, avTimeMark{
				qpc: f.before + (f.after-f.before)/2, mediaMS: float64(f.at) / float64(time.Millisecond), spanMS: span,
			})
		}
	}
	if s.intervals != 0 {
		s.mean /= float64(s.intervals)
	}
	return s
}

func reportFixturePresents(t *testing.T, frames []avPresent, tones []int64, audio bool, expected float64, seek int64, long bool) error {
	t.Helper()
	phases := []avPresentPhase{{"startup", 0, 5 * time.Second, 2, false}, {"steady", 5 * time.Second, 15 * time.Second, 5, false}}
	if long {
		phases = append(phases, avPresentPhase{"late", 150 * time.Second, 165 * time.Second, 8, false},
			avPresentPhase{"post-seek", 176750 * time.Millisecond, 180 * time.Second, 2, true})
	}
	slices.SortFunc(frames, func(a, b avPresent) int {
		if a.before < b.before {
			return -1
		}
		if a.before > b.before {
			return 1
		}
		return 0
	})
	ok := true
	for _, phase := range phases {
		s := summarizeFixturePresents(frames, phase, seek)
		t.Logf("av-present phase=%s pictures=%d intervals=%d mean_interval_ms=%.3f worst_interval_ms=%.3f max_dxgi_call_ms=%.3f flashes=%d bad_timestamps=%d",
			phase.name, s.count, s.intervals, s.mean, s.worst, s.maxCall, len(s.markers), s.bad)
		if s.intervals == 0 || s.bad != 0 || len(s.markers) < phase.minimum {
			t.Logf("av-sync phase=%s status=unverified reason=insufficient-valid-target-presents", phase.name)
			ok = false
			continue
		}
		if !audio {
			continue
		}
		var candidates []int64
		for _, tone := range tones {
			if (seek > 0 && tone >= seek) == phase.postSeek {
				candidates = append(candidates, tone)
			}
		}
		pairs := pairFixtureAV(s.markers, candidates, expected)
		var deltas []float64
		for _, pair := range pairs {
			deltas = append(deltas, pair.deltaMS)
			t.Logf("av-pair phase=%s media_ms=%.3f present_mid_qpc_100ns=%d tone_qpc_100ns=%d tone_minus_present_mid_ms=%.3f dxgi_bracket_ms=[%.3f,%.3f] expected_ms=%+.0f residual_ms=%+.3f",
				phase.name, pair.mediaMS, pair.presentQPC, pair.toneQPC, pair.deltaMS, pair.deltaMS-pair.spanMS/2, pair.deltaMS+pair.spanMS/2, expected, pair.deltaMS-expected)
		}
		if len(pairs) < phase.minimum {
			t.Logf("av-sync phase=%s status=unverified reason=insufficient-unambiguous-tone-pairs pairs=%d flashes=%d", phase.name, len(pairs), len(s.markers))
			ok = false
			continue
		}
		slices.Sort(deltas)
		n := len(deltas)
		median := (deltas[(n-1)/2] + deltas[n/2]) / 2
		t.Logf("av-sync phase=%s status=measured-at-dxgi-and-loopback pairs=%d unpaired_flashes=%d median_ms=%.3f median_residual_ms=%+.3f min_ms=%.3f max_ms=%.3f",
			phase.name, n, len(s.markers)-n, median, median-expected, deltas[0], deltas[n-1])
	}
	if !ok {
		return fmt.Errorf("A/V unverified: incomplete Present or process audio observations")
	}
	return nil
}

func TestFixturePresentIntervalsAndPhases(t *testing.T) {
	const ms = time.Millisecond
	frames := []avPresent{
		{at: 4990 * ms, before: 9_950_000, after: 9_980_000},
		{at: 5000 * ms, before: 10_000_000, after: 10_020_000, flash: true},
		{at: 5017 * ms, before: 10_170_000, after: 10_220_000, flash: true},
		{at: 5040 * ms, before: 10_400_000, after: 10_480_000},
		{at: 15000 * ms, before: 25_000_000, after: 25_010_000},
		{at: 177000 * ms, before: 29_000_000, after: 29_500_000, flash: true},
		{at: 177000 * ms, before: 31_000_000, after: 31_100_000, flash: true},
	}
	steady := summarizeFixturePresents(frames, avPresentPhase{"steady", 5000 * ms, 15000 * ms, 1, false}, 30_000_000)
	if len(steady.markers) != 1 || steady.markers[0].qpc != 10_010_000 || steady.count != 3 ||
		steady.intervals != 2 || steady.mean != 23 || steady.worst != 26 || steady.maxCall != 8 {
		t.Fatalf("wrong steady output: %+v", steady)
	}
	post := summarizeFixturePresents(frames, avPresentPhase{"post-seek", 176750 * ms, 180000 * ms, 1, true}, 30_000_000)
	if len(post.markers) != 1 || post.markers[0].qpc != 31_050_000 {
		t.Fatalf("mixed generations: %+v", post)
	}
}
