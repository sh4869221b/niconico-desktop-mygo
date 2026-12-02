//go:build (windows && (amd64 || arm64)) || mygo_frameserver

package video

import (
	"cmp"
	"math"
	"time"
)

const mfStartClockProbeInterval = 250 * time.Millisecond

type mfStartClockProbeCount uint8

const (
	clockSamples mfStartClockProbeCount = iota
	clockAcrossPauseCall
	clockAcrossNotification
	clockPairsSplitByNotification
	clockBeforeSeeked
	clockInvalid
	clockInvalidPTS
	clockAfterTargetPTSOK
	clockPairs
	clockUnchanged
	clockForward
	clockBackward
	clockPTSUnchanged
	clockPTSForward
	clockPTSBackward
	clockUnchangedAheadPTSOK
	clockChangedWithFixedPTS
	clockFixedWithChangedPTS
	clockProbeCount
)

var mfStartClockProbeStage = [clockProbeCount]string{
	clockSamples:                  "clock_samples",
	clockAcrossPauseCall:          "clock_sample_across_pause_call",
	clockAcrossNotification:       "clock_sample_crossed_notification",
	clockPairsSplitByNotification: "clock_pairs_split_by_notification",
	clockBeforeSeeked:             "clock_sample_before_seeked",
	clockInvalid:                  "clock_sample_nonfinite",
	clockInvalidPTS:               "clock_sample_invalid_pts",
	clockAfterTargetPTSOK:         "clock_ahead_pts_ok",
	clockPairs:                    "clock_pairs",
	clockUnchanged:                "clock_unchanged",
	clockForward:                  "clock_forward",
	clockBackward:                 "clock_backward",
	clockPTSUnchanged:             "clock_pts_unchanged",
	clockPTSForward:               "clock_pts_forward",
	clockPTSBackward:              "clock_pts_backward",
	clockUnchangedAheadPTSOK:      "clock_unchanged_ahead_pts_ok",
	clockChangedWithFixedPTS:      "clock_changed_pts_fixed",
	clockFixedWithChangedPTS:      "clock_fixed_pts_changed",
}

type mfStartClockNotice struct {
	revision uint64
	seeked   uint64
}

// A probe belongs to one engine owner and is reset before each startup seek.
// Only the latest pairable values are kept, solely to derive the counters.
type mfStartClockProbe struct {
	next     time.Time
	pending  bool
	before   mfStartClockNotice
	counts   [clockProbeCount]uint32
	havePrev bool
	prev     mfStartClockNotice
	clock    float64
	pts      int64
	ahead    bool
}

func (p *mfStartClockProbe) begin(now time.Time) bool {
	p.pending = !now.Before(p.next)
	if p.pending {
		p.next = now.Add(mfStartClockProbeInterval)
	}
	return p.pending
}

func (p *mfStartClockProbe) observe(s *mfStart, after mfStartClockNotice, clock float64, pts int64) {
	p.pending = false
	p.counts[clockSamples]++
	switch {
	case s.phase == startPreroll:
		// This tick was taken before Pause, this clock after the call.
		p.counts[clockAcrossPauseCall]++
	case p.before != after:
		p.counts[clockAcrossNotification]++
	case s.seekGeneration != 0 && p.before.seeked == s.seekBefore:
		p.counts[clockBeforeSeeked]++
	case math.IsNaN(clock) || math.IsInf(clock, 0):
		p.counts[clockInvalid]++
	case pts < 0:
		p.counts[clockInvalidPTS]++
	default:
		p.compare(s.target, after, clock, pts)
		return
	}
	p.havePrev = false
}

func (p *mfStartClockProbe) compare(target time.Duration, notice mfStartClockNotice, clock float64, pts int64) {
	ahead := mfStartPictureRejections(target, clock, pts) == mfStartClockAfter
	if ahead {
		p.counts[clockAfterTargetPTSOK]++
	}
	switch {
	case p.havePrev && p.prev != notice:
		p.counts[clockPairsSplitByNotification]++
	case p.havePrev:
		p.counts[clockPairs]++
		clockMotion, ptsMotion := cmp.Compare(clock, p.clock), cmp.Compare(pts, p.pts)
		switch clockMotion {
		case 0:
			p.counts[clockUnchanged]++
			if ahead && p.ahead {
				p.counts[clockUnchangedAheadPTSOK]++
			}
		case 1:
			p.counts[clockForward]++
		case -1:
			p.counts[clockBackward]++
		}
		switch ptsMotion {
		case 0:
			p.counts[clockPTSUnchanged]++
		case 1:
			p.counts[clockPTSForward]++
		case -1:
			p.counts[clockPTSBackward]++
		}
		if clockMotion != 0 && ptsMotion == 0 {
			p.counts[clockChangedWithFixedPTS]++
		}
		if clockMotion == 0 && ptsMotion != 0 {
			p.counts[clockFixedWithChangedPTS]++
		}
	}
	p.havePrev, p.prev, p.clock, p.pts, p.ahead = true, notice, clock, pts, ahead
}

func (p *mfStartClockProbe) flush(generation uint32, record func(string, uint32, uint32)) {
	for kind, count := range p.counts {
		if count != 0 {
			record(mfStartClockProbeStage[kind], generation, count)
		}
	}
	*p = mfStartClockProbe{}
}
