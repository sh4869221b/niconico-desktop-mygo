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
func EnableReal() *Recorder {
	r := &Recorder{real: true}
	active.Store(r)
	return r
}

func PresentResult(window uintptr, start time.Time, ok bool, w, h int, hardware bool) {
	r := active.Load()
	if r == nil || start.IsZero() {
		return
	}
	at := time.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	if (r.real && (r.window == 0 || r.window != window)) || r.start.IsZero() || !r.end.IsZero() {
		return
	}
	r.recordLocked(Present, start, at, 0, ok, 0)
	if r.width == 0 {
		r.width, r.height, r.rendererHardware = w, h, hardware
	} else if r.width != w || r.height != h || r.rendererHardware != hardware {
		r.geometryChanged = true
	}
}

func RealStamp() time.Time {
	if r := active.Load(); r != nil && r.real {
		return time.Now()
	}
	return time.Time{}
}

func Decoded(w, h int) {
	if r := active.Load(); r != nil && r.real {
		r.mu.Lock()
		defer r.mu.Unlock()
		if !r.end.IsZero() {
			return
		}
		if r.decodedWidth == 0 {
			r.decodedWidth, r.decodedHeight = w, h
		} else if r.decodedWidth != w || r.decodedHeight != h {
			r.decodedChanged = true
		}
	}
}

func Buffering(started bool) {
	if r := active.Load(); r != nil && r.real {
		now := time.Now()
		r.mu.Lock()
		defer r.mu.Unlock()
		if !r.end.IsZero() {
			return
		}
		r.buffering = started
		r.bufferEvents++
		stage := BufferEnded
		if started {
			stage = BufferStarted
		}
		r.recordLocked(stage, now, now, 0, true, 0)
	}
}
