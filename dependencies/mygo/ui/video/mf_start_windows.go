//go:build windows && (amd64 || arm64)

package video

import (
	"errors"
	"time"
	"unsafe"

	"github.com/egoist/mygo/internal/media"
)

func (e *mfEngine) PrepareStart(at time.Duration) {
	e.flushStartClock()
	e.start = &mfStart{target: at}
	e.SetMuted(e.userMuted)
	const preloadAutomatic = 4 // MF_MEDIA_ENGINE_PRELOAD_AUTOMATIC
	hr := call(e.engine, engineSetPreload, preloadAutomatic)
	e.traceStartup("preload", uint32(hr))
}

func (e *mfEngine) PresentStart() {
	if e.start == nil || e.start.phase != startReady {
		return
	}
	e.experiment.observeGPUStart(gpuStartReleased)
	e.flushStartClock()
	e.start = nil
	e.SetMuted(e.userMuted)
}

func (e *mfEngine) startError(reason string) (media.Picture, bool, bool) {
	call(e.engine, enginePause)
	e.mu.Lock()
	e.state, e.err = media.Failed, errors.New(reason)
	e.mu.Unlock()
	return media.Picture{}, false, false
}

func (e *mfEngine) seekStart(s *mfStart) bool {
	e.flushStartClock()
	e.mu.Lock()
	target := s.beginSeek(e.seekEvents)
	e.landed = false
	e.mu.Unlock()
	hr := callSetDouble(e.engine, engineSetCurrentTime, target.Seconds())
	e.traceStartup("seek_generation", s.seekGeneration)
	e.traceStartup("restore_seek", uint32(hr))
	return !failed(hr)
}

func (e *mfEngine) restorePrerollTarget(s *mfStart) (media.Picture, bool, bool) {
	if !e.seekStart(s) {
		return e.startError("Media Foundation could not restore the initial position")
	}
	return media.Picture{}, false, false
}

func (e *mfEngine) startSeekNotified(s *mfStart) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.seekEvents != s.seekBefore
}

func (e *mfEngine) startPausedAndIdle() bool {
	return call(e.engine, engineIsSeeking) == 0 && call(e.engine, engineIsPaused) != 0
}

func (e *mfEngine) playPreroll(s *mfStart) bool {
	if call(e.engine, engineGetMuted) == 0 &&
		(failed(call(e.engine, engineSetMuted, 1)) || call(e.engine, engineGetMuted) == 0) {
		return false
	}
	s.prerolled, s.phase = true, startPreroll
	hr := call(e.engine, enginePlay)
	e.traceStartup("preroll_play", uint32(hr))
	return !failed(hr)
}

func (e *mfEngine) startFrame(now time.Time) (media.Picture, bool, bool) {
	s := e.start
	if s.phase == startReady {
		return e.picture(false)
	}
	const haveMetadata, haveCurrentData = 1, 2
	e.traceStartup("poll_phase", uint32(s.phase))
	ready := call(e.engine, engineGetReadyState)
	e.traceStartup("ready_state", uint32(ready))
	if state, _ := e.State(); state == media.Failed {
		return media.Picture{}, false, false
	}
	if ready < haveMetadata {
		return media.Picture{}, false, false
	}
	if call(e.engine, engineHasVideo) == 0 && ready >= haveCurrentData {
		return e.startError("Media Foundation found no video track")
	}
	if s.phase == startLoad {
		if duration := e.Duration(); duration > 0 && s.target >= duration {
			s.target = max(0, duration-time.Second/30)
		}
		s.phase = startPaused
		if s.target > 0 {
			if !e.seekStart(s) {
				return e.startError("Media Foundation could not seek to the initial position")
			}
			return media.Picture{}, false, false
		}
	}
	independent := e.experiment != nil && e.experiment.independent
	if s.phase == startPausing {
		if !s.prerollCanRestore(e.startPausedAndIdle()) {
			return media.Picture{}, false, false
		}
		e.traceStartup("preroll_pause_confirmed", 0)
		return e.restorePrerollTarget(s)
	}
	// For a repair, only use a completion observed before sampling
	// this tick. A callback can arrive while reading the frame or clock.
	seekCompletedBeforeTick := independent && (s.seekConfirmed ||
		s.phase == startSeeking && e.startSeekNotified(s))
	if x := e.experiment; x != nil && x.clockProbe != nil && x.clockProbe.begin(now) {
		x.clockProbe.before = e.startClockNotice()
	}
	var pts int64
	tick := call(e.engine, engineOnVideoStreamTick, uintptr(unsafe.Pointer(&pts)))
	e.traceStartup("tick", uint32(tick))
	fresh := tick == 0
	seeking := call(e.engine, engineIsSeeking) != 0
	if s.phase == startPreroll {
		if !fresh || seeking {
			return media.Picture{}, false, false
		}
		hr := call(e.engine, enginePause)
		e.traceStartup("preroll_pause", uint32(hr))
		if failed(hr) {
			return e.startError("Media Foundation could not stop preroll")
		}
		// Avoid seeking to the same position if preroll produced the target
		// picture before the clock moved. A no-op seek may never notify us.
		rejected := e.captureStart(s, pts)
		if rejected == 0 {
			return e.picture(true)
		}
		// Pause is asynchronous. Restore only after the independent
		// engine confirms that preroll has stopped.
		if independent && !s.prerollCanRestore(rejected != mfStartAwaitPause) {
			e.traceStartup("preroll_pause_pending", 0)
			return media.Picture{}, false, false
		}
		return e.restorePrerollTarget(s)
	}
	// The target frame can arrive before the async seeked notification.
	// Transfer it on this tick once the seek, clock and frame agree.
	rejected := mfStartAwaitPause
	if fresh && !seeking {
		rejected = e.captureStart(s, pts)
		if rejected == 0 {
			return e.picture(true)
		}
	}
	if s.phase == startSeeking {
		seeked := e.startSeekNotified(s)
		pausedAtTarget := false
		if independent && s.prerolled && !seeked && !seeking &&
			call(e.engine, engineIsPaused) != 0 {
			pausedAtTarget = mfStartClockMatches(s.target, callGetDouble(e.engine, engineGetCurrentTime))
		}
		settled := s.settleSeek(seeking, seeked, pausedAtTarget)
		if settled && !seeked {
			e.traceStartup("seek_observed", 0)
		}
		if !settled && s.prerolled {
			return media.Picture{}, false, false
		}
	}
	if independent {
		if seekCompletedBeforeTick && rejected == mfStartClockAfter {
			e.traceStartup("clock_ahead_after_seek", s.seekGeneration)
		}
		if s.shouldRealignClock(seekCompletedBeforeTick, rejected) {
			e.traceStartup("clock_realign", s.seekGeneration)
			return e.restorePrerollTarget(s)
		}
	}
	if !s.prerolled {
		if !e.playPreroll(s) {
			return e.startError("Media Foundation could not prepare the initial frame")
		}
	} else if !fresh && !s.stepped && ready >= haveCurrentData && e.ex != 0 && call(e.engine, engineIsPaused) != 0 {
		// Some engines need a paused frame-step after a seek. Its result
		// still has to match both the requested clock and the frame time.
		s.stepped = true
		hr := call(e.ex, engineExFrameStep, 1)
		e.traceStartup("frame_step", uint32(hr))
	} else if fresh && s.stepped && !s.reseeked {
		// FrameStep can advance the clock. With the decoder now warm, seek
		// again and require a new picture from the initial position.
		s.reseeked = true
		if !e.seekStart(s) {
			return e.startError("Media Foundation could not restore the initial position after stepping")
		}
	}
	return media.Picture{}, false, false
}

func (e *mfEngine) captureStart(s *mfStart, pts int64) mfStartRejection {
	if !e.startPausedAndIdle() {
		e.traceStartup("capture_waits_for_pause", 0)
		return mfStartAwaitPause
	}
	clock := callGetDouble(e.engine, engineGetCurrentTime)
	if x := e.experiment; x != nil && x.clockProbe != nil && x.clockProbe.pending {
		x.clockProbe.observe(s, e.startClockNotice(), clock, pts)
	}
	rejected := s.acceptPicture(clock, pts, func() bool {
		e.traceStartup("capture_candidate", 0)
		return e.captureFrame(pts)
	})
	if rejected != 0 {
		e.traceStartup("capture_incomplete", uint32(rejected))
		return rejected
	}
	e.mu.Lock()
	e.landed = false
	e.mu.Unlock()
	return 0
}

func (e *mfEngine) startClockNotice() mfStartClockNotice {
	e.mu.Lock()
	defer e.mu.Unlock()
	return mfStartClockNotice{revision: e.clockNoticeRevision, seeked: e.seekEvents}
}

func (e *mfEngine) flushStartClock() {
	x := e.experiment
	if x == nil || x.clockProbe == nil || e.start == nil {
		return
	}
	// A successful transfer stops the per-tick startup probes, but the
	// measured pairs still belong in this generation's final counts.
	x.clockProbe.flush(e.start.seekGeneration, func(stage string, generation, count uint32) {
		x.startup(e.id, stage, generation, count)
	})
}
