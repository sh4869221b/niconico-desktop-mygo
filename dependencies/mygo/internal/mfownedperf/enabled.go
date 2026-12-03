//go:build windows && amd64 && mygo_mfgpudiag && !mygo_measure58 && !mygo_measure60

package mfownedperf

import (
	"sync/atomic"
	"time"
)

var active atomic.Pointer[Recorder]

func Enable() *Recorder { r := newRecorder(); active.Store(r); return r }
func Disable()          { active.Store(nil) }
func Stamp() time.Time {
	if active.Load() != nil {
		return time.Now()
	}
	return time.Time{}
}
func Done(stage Stage, start time.Time, ok bool) {
	if r := active.Load(); r != nil && !start.IsZero() {
		r.record(stage, start, time.Now(), 0, ok, 0)
	}
}
func Mark(stage Stage) { Done(stage, Stamp(), true) }
func Transferred(pts int64) {
	if r := active.Load(); r != nil {
		now := time.Now()
		r.record(Transfer, now, now, 0, true, pts)
	}
}
func MFHardware(hardware bool) {
	if r := active.Load(); r != nil {
		r.mu.Lock()
		r.mfHardware = hardware
		r.mu.Unlock()
	}
}
func Framebuffer(w, h int, hardware bool) {
	if r := active.Load(); r != nil {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.start.IsZero() || !r.end.IsZero() {
			return
		}
		if r.width == 0 {
			r.width, r.height, r.rendererHardware = w, h, hardware
		} else if r.width != w || r.height != h || r.rendererHardware != hardware {
			r.geometryChanged = true
		}
	}
}
