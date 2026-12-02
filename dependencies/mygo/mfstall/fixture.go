//go:build mygo_mf_stall_observer && mygo_mf_stall_fixture

package mfstall

import "sync/atomic"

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
