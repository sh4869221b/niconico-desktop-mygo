//go:build amd64 || arm64

package video

import (
	"math"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/internal/scene"
)

type mfFrameExperiment struct {
	independent  bool
	delay        time.Duration
	stop         <-chan struct{}
	protected    *scene.Surface
	seek         *mfFrameSeek
	trace        func(frameTransfer)
	startup      func(uint64, string, uint32, uint32)
	clockProbe   *mfStartClockProbe
	firstFrame   atomic.Bool
	ownedFixture bool
	ownedHold    func(<-chan struct{})
	beforeOpen   func(<-chan struct{}) error
}

func (x *mfFrameExperiment) noteStartup(id uint64, stage string, value uint32) {
	if x != nil && x.startup != nil && !x.firstFrame.Load() {
		x.startup(id, stage, value, 1)
	}
}

func (e *mfEngine) traceStartup(stage string, value uint32) {
	e.experiment.noteStartup(e.id, stage, value)
}

type frameTransfer struct {
	id                          uint64
	at, started                 time.Time
	nativeElapsed, mutexElapsed time.Duration
	pts                         int64
	w, h                        int
	ok, closed                  bool
}

func (x *mfFrameExperiment) transfer(e *mfEngine, f *sharedFrame, w, h int, pts int64) bool {
	transfer := frameTransfer{id: e.id, started: time.Now(), pts: pts, w: w, h: h}
	hr := call(f.mutex, keyedAcquireSync, 0, videoAcquireTimeout)
	transfer.mutexElapsed = time.Since(transfer.started)
	if hr == 0x80 { // WAIT_ABANDONED
		e.freeFrame(f)
	}
	if hr != 0 {
		x.record(transfer)
		return false
	}
	if x.ownedFixture {
		hr := e.transferToTexture(f, w, h)
		if hr == 0 && x.ownedHold != nil {
			x.ownedHold(x.stop)
		}
		releaseHR := call(f.mutex, keyedReleaseSync, 0)
		if releaseHR != 0 {
			e.freeFrame(f)
		}
		return hr == 0 && releaseHR == 0
	}
	defer call(f.mutex, keyedReleaseSync, 0)
	nativeStart := time.Now()
	hr = e.transferToTexture(f, w, h)
	transfer.nativeElapsed, transfer.ok = time.Since(nativeStart), hr == 0
	if x.delay > 0 && transfer.ok {
		// Keep the completed texture unavailable for this long. Its PTS
		// still identifies the picture copied on the original tick.
		timer := time.NewTimer(x.delay)
		defer timer.Stop()
		select {
		case <-x.stop:
			return false
		case <-timer.C:
		}
	}
	x.record(transfer)
	if x.independent {
		return transfer.ok
	}
	return !failed(hr)
}

func (x *mfFrameExperiment) record(transfer frameTransfer) {
	if x.trace != nil {
		transfer.at = time.Now()
		x.trace(transfer)
	}
}

func (x *mfFrameExperiment) closed(id uint64) {
	if x.trace != nil {
		x.trace(frameTransfer{id: id, at: time.Now(), closed: true})
	}
}

type mfFrameSeek struct {
	target time.Duration
	issued time.Time
	paused bool
}

func (s mfFrameSeek) matches(e *mfEngine, pts int64) bool {
	if call(e.engine, engineIsSeeking) != 0 || pts < 0 {
		return false
	}
	const tolerance = 0.5
	clock := callGetDouble(e.engine, engineGetCurrentTime)
	picture := float64(pts) / 10_000_000
	target := s.target.Seconds()
	progress := 0.0
	if !s.paused {
		progress = time.Since(s.issued).Seconds() * e.frameRate
	}
	return math.Abs(picture-clock) <= tolerance &&
		picture >= target-tolerance && picture <= target+tolerance+progress &&
		clock >= target-tolerance && clock <= target+tolerance+progress
}

func (e *mfEngine) protectSurface(surface *scene.Surface) {
	e.experiment.protected = surface
}
