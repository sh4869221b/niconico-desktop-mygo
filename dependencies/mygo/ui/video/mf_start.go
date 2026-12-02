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
	startPausing
)

type mfStart struct {
	target         time.Duration
	phase          mfStartPhase
	seekBefore     uint64
	prerolled      bool
	stepped        bool
	reseeked       bool
	seekGeneration uint32
	seekConfirmed  bool
	clockAhead     bool
	clockRealigned bool
}

func (s *mfStart) beginSeek(seekEvents uint64) time.Duration {
	s.seekGeneration++
	s.seekBefore, s.seekConfirmed, s.clockAhead = seekEvents, false, false
	s.phase = startSeeking
	return s.target
}

func (s *mfStart) prerollCanRestore(pausedAndIdle bool) bool {
	if !pausedAndIdle {
		s.phase = startPausing
	}
	return pausedAndIdle
}

// settleSeek clears the notification gate once the decoder has settled.
// During muted preroll the independent engine can also prove settlement
// by reading a paused clock at the requested position, even for a no-op seek.
func (s *mfStart) settleSeek(seeking, seeked, pausedAtTarget bool) bool {
	if seeking || !seeked && !pausedAtTarget {
		return false
	}
	s.phase, s.seekConfirmed = startPaused, seeked
	return true
}

// Wait for repeated, clock-only failures sampled after a seek completion.
// Retry the original target once, with the regular frame acceptance gate.
func (s *mfStart) shouldRealignClock(seekCompletedBeforeTick bool, rejected mfStartRejection) bool {
	if !s.prerolled || s.clockRealigned || !seekCompletedBeforeTick || rejected != mfStartClockAfter {
		s.clockAhead = false
		return false
	}
	if s.clockAhead {
		s.clockRealigned = true
		return true
	}
	s.clockAhead = true
	return false
}

func mfStartClockMatches(target time.Duration, seconds float64) bool {
	return math.Abs(seconds-target.Seconds()) <= 0.016
}

// These bits are reported as aggregate counts. Keep the values stable so
// the startup diagnostics can distinguish overlapping clock and PTS failures.
type mfStartRejection uint32

const (
	mfStartClockNonfinite mfStartRejection = 1 << iota
	mfStartClockBefore
	mfStartClockAfter
	mfStartPTSNegative
	mfStartPTSBefore
	mfStartPTSAfter
	mfStartTransferFailed
	mfStartAwaitPause // Internal; reported as capture_waits_for_pause.
)

func (s *mfStart) acceptPicture(clock float64, pts int64, transfer func() bool) mfStartRejection {
	if rejected := mfStartPictureRejections(s.target, clock, pts); rejected != 0 {
		return rejected
	}
	if !transfer() {
		return mfStartTransferFailed
	}
	s.phase = startReady
	return 0
}

func mfStartPictureRejections(target time.Duration, seconds float64, pts int64) mfStartRejection {
	var rejected mfStartRejection
	switch {
	case math.IsNaN(seconds) || math.IsInf(seconds, 0):
		rejected |= mfStartClockNonfinite
	case !mfStartClockMatches(target, seconds):
		if seconds < target.Seconds() {
			rejected |= mfStartClockBefore
		} else {
			rejected |= mfStartClockAfter
		}
	}
	// The decoded frame can begin before the paused clock. Keep the
	// comparison in the original units and report both sides of the gate.
	offset := float64(pts)/10_000_000 - target.Seconds()
	if pts < 0 {
		rejected |= mfStartPTSNegative
	}
	switch {
	case offset < -0.25:
		rejected |= mfStartPTSBefore
	case offset > 0.10:
		rejected |= mfStartPTSAfter
	}
	return rejected
}
