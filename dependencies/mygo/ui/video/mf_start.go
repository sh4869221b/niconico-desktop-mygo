//go:build (windows && (amd64 || arm64)) || mygo_frameserver

package video

import (
	"math"
	"time"
)

type mfStartPhase uint8

const (
	startLoad mfStartPhase = iota
	startPaused
	startSeeking
	startPreroll
	startReady
)

type mfStart struct {
	target     time.Duration
	phase      mfStartPhase
	seekBefore uint64
	prerolled  bool
	stepped    bool
	reseeked   bool
}

// settleSeek clears the notification gate once the decoder has settled.
// During muted preroll the independent engine can also prove settlement
// by reading a paused clock at the requested position, even for a no-op seek.
func (s *mfStart) settleSeek(seeking, seeked, pausedAtTarget bool) bool {
	if seeking || !seeked && !pausedAtTarget {
		return false
	}
	s.phase = startPaused
	return true
}

func mfStartClockMatches(target time.Duration, seconds float64) bool {
	return math.Abs(seconds-target.Seconds()) <= 0.016
}

func (s *mfStart) acceptPicture(clock float64, pts int64, transfer func() bool) bool {
	if !mfStartMatches(s.target, clock, pts) || !transfer() {
		return false
	}
	s.phase = startReady
	return true
}

func mfStartMatches(target time.Duration, seconds float64, pts int64) bool {
	// GetCurrentTime is the paused clock; the decoded frame can begin
	// before it (the requested time can lie inside that frame).
	offset := float64(pts)/10_000_000 - target.Seconds()
	return mfStartClockMatches(target, seconds) && pts >= 0 && offset >= -0.25 && offset <= 0.10
}
