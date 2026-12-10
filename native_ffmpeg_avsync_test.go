package main

import "testing"

type avTimeMark struct {
	qpc     int64
	mediaMS float64
}

type avPair struct{ mediaMS, deltaMS float64 }

// A tone is assigned only if both sides have exactly one eligible partner
// within the sub-second search window. Missing/duplicate observations remain
// visible. Delays outside the matching window are unverified, not clamped.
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
			pairs = append(pairs, avPair{f.mediaMS, float64(tones[j]-f.qpc) / 10_000})
		}
	}
	return pairs
}

func TestFixtureAVPairsQPCOffsetAndLeavesAmbiguousEventsUnpaired(t *testing.T) {
	frames := []avTimeMark{{30_000_000, 3000}, {40_000_000, 4000}, {50_000_000, 5000}, {60_000_000, 6000}}
	tones := []int64{32_510_000, 42_450_000, 52_400_000, 52_700_000}
	got := pairFixtureAV(frames, tones, 250)
	if len(got) != 2 || got[0] != (avPair{3000, 251}) || got[1] != (avPair{4000, 245}) {
		t.Fatalf("incorrect QPC pairing: %+v", got)
	}
	got = pairFixtureAV([]avTimeMark{{30_000_000, 177000}}, []int64{29_900_000}, 0)
	if len(got) != 1 || got[0] != (avPair{177000, -10}) {
		t.Fatalf("lost signed boundary-seek offset: %+v", got)
	}
}
