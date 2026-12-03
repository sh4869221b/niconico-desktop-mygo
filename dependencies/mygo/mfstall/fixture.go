//go:build mygo_mf_stall_observer && mygo_mf_stall_fixture

package mfstall

import (
	"sync/atomic"
	"time"
)

func StartFixtureFlight() *Recorder { return start(false, true) }

// The generated-media fixture starts the ring on its own existing view path,
// after a picture and a confirmed app position. It uses no extra MF poll.
func (r *Recorder) ObserveFixtureFlight(position time.Duration, buffering bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.guest || r.stopped || r.flight == nil {
		return
	}
	at := r.now()
	if r.flight.opened == 0 {
		r.flight.opened = at
	}
	r.noteFlightClock(at, position, true, buffering)
}

type fixtureFlag struct{ atomic.Pointer[func()] }

func (r *Recorder) ArmSyntheticFixture(hold func()) { r.fixtureHold.Store(&hold) }

func (w *Writer) FixtureHold() {
	if w.r == nil || w.r.guest {
		return
	}
	if hold := w.r.fixtureHold.Swap(nil); hold != nil {
		w.event.Injected = true
		(*hold)()
	}
}
