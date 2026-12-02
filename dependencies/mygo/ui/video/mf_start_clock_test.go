//go:build mygo_frameserver

package video

import (
	"testing"
	"time"
)

func TestFrameServerStartWaitsForPrerollPauseBeforeRestoring(t *testing.T) {
	s := mfStart{target: 2 * time.Second, phase: startPreroll, prerolled: true}
	// Pause returned success, but native IsPaused is still false. A tick
	// while the pause is pending must not send a seek to the playing engine.
	for i := 0; i < 2; i++ {
		if s.prerollCanRestore(false) || s.phase != startPausing || s.seekGeneration != 0 {
			t.Fatal("issued a seek before the preroll engine was paused and idle")
		}
	}
	if !s.prerollCanRestore(true) {
		t.Fatal("did not restore after confirming the pause")
	}
	if at := s.beginSeek(7); at != 2*time.Second || s.seekGeneration != 1 || s.seekBefore != 7 {
		t.Fatalf("restore = %v, generation = %d, prior notifications = %d", at, s.seekGeneration, s.seekBefore)
	}
}

func TestFrameServerStartRealignsClockAfterSeek(t *testing.T) {
	for _, target := range []time.Duration{0, 2 * time.Second} {
		t.Run(target.String(), func(t *testing.T) {
			s := mfStart{target: target, phase: startPreroll, prerolled: true}
			seekEvents := uint64(7)
			if got := s.beginSeek(seekEvents); got != target {
				t.Fatalf("restore changed the requested position to %v", got)
			}

			pts := int64(target / (100 * time.Nanosecond))
			ahead := target.Seconds() + 0.033
			transferred := 0
			transfer := func() bool { transferred++; return true }
			// A correct PTS can arrive with the clock still ahead. A
			// SEEKED notification during that tick does not qualify it.
			notifiedBeforeTick := seekEvents != s.seekBefore
			rejected := s.acceptPicture(ahead, pts, transfer)
			seekEvents++
			if rejected != mfStartClockAfter || !s.settleSeek(false, seekEvents != s.seekBefore, false) {
				t.Fatal("failed to model the paused seek completion with a leading clock")
			}
			if s.shouldRealignClock(notifiedBeforeTick, rejected) || transferred != 0 {
				t.Fatal("retried or transferred using a tick sampled before SEEKED")
			}

			// Require two qualified samples from the settled seek. A
			// rejection with a bad PTS (or during seeking) breaks the run.
			if s.shouldRealignClock(s.seekConfirmed, rejected) ||
				s.shouldRealignClock(s.seekConfirmed, mfStartClockAfter|mfStartPTSAfter) ||
				s.shouldRealignClock(s.seekConfirmed, rejected) ||
				s.shouldRealignClock(s.seekConfirmed, mfStartAwaitPause) {
				t.Fatal("retried without two consecutive clock-only rejections")
			}
			if s.shouldRealignClock(s.seekConfirmed, rejected) || !s.shouldRealignClock(s.seekConfirmed, rejected) {
				t.Fatal("settled seek with persistently leading clock did not retry")
			}

			if got := s.beginSeek(seekEvents); got != target || s.seekGeneration != 2 || s.seekConfirmed || s.clockAhead {
				t.Fatalf("realignment must start a fresh generation at %v; got %+v", target, s)
			}
			// A stale notification count cannot settle the new seek,
			// and no presentation is allowed while its clock is ahead.
			if s.settleSeek(false, seekEvents != s.seekBefore, false) ||
				s.acceptPicture(ahead, pts, transfer) != mfStartClockAfter || transferred != 0 {
				t.Fatal("realignment generation accepted the previous clock")
			}
			seekEvents++
			if !s.settleSeek(false, seekEvents != s.seekBefore, false) ||
				s.shouldRealignClock(s.seekConfirmed, rejected) || s.shouldRealignClock(s.seekConfirmed, rejected) {
				t.Fatal("realignment can only retry once per startup")
			}
			if got := s.acceptPicture(target.Seconds(), pts, transfer); got != 0 || transferred != 1 || s.phase != startReady {
				t.Fatalf("exact position with valid PTS did not display: flags=%d, transfers=%d", got, transferred)
			}
		})
	}
}

func TestFrameServerStartClockSamplesStayInTheirSeekGeneration(t *testing.T) {
	s := mfStart{target: time.Second, prerolled: true}
	s.beginSeek(20)
	if !s.settleSeek(false, 21 != s.seekBefore, false) || s.shouldRealignClock(s.seekConfirmed, mfStartClockAfter) {
		t.Fatal("the first completed seek should collect one sample")
	}
	// The existing FrameStep recovery can issue a fresh seek before a
	// second eligible clock sample arrives.
	s.beginSeek(21)
	if s.settleSeek(true, 22 != s.seekBefore, false) || s.shouldRealignClock(s.seekConfirmed, mfStartClockAfter) {
		t.Fatal("a completion notification alone qualified a still-seeking clock")
	}
	if !s.settleSeek(false, 22 != s.seekBefore, false) || s.shouldRealignClock(s.seekConfirmed, mfStartClockAfter) {
		t.Fatal("first sample of a new seek reused the preceding generation")
	}
}
