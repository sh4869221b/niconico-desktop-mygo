//go:build windows && (amd64 || arm64) && mygo_frameserver && mygo_mf_owned_fixture && mygo_mf_owned_perf && !mygo_measure58 && !mygo_measure60

package mfownedperf

import (
	"sync/atomic"
	"time"
)

var active atomic.Pointer[Recorder]

func Enable(owner bool) *Recorder {
	r := newRecorder(owner)
	active.Store(r)
	return r
}

func Disable() { active.Store(nil) }

func Owner() bool {
	r := active.Load()
	return r != nil && r.owner
}

func MarkBitmap(id uint64) {
	if r := active.Load(); r != nil {
		r.bitmapID = id // Window thread, as is UploadStart.
	}
}

func OwnedBitmap(id uint64) bool {
	r := active.Load()
	return r != nil && r.owner && r.bitmapID == id
}

func UploadStart(id, frame uint64) time.Time {
	if r := active.Load(); r != nil && r.markUpload(id, frame) {
		return time.Now()
	}
	return time.Time{}
}

// ReusedBitmap counts a renderer frame at most once, and only when its
// video texture was already current before this frame.
func ReusedBitmap(id, frame uint64) {
	if r := active.Load(); r != nil && r.markReuse(id, frame) {
		now := time.Now()
		r.record(VideoReuse, now, now, 0, true, 0)
	}
}

func Stamp() time.Time {
	if active.Load() != nil {
		return time.Now()
	}
	return time.Time{}
}

func Done(stage Stage, start time.Time, bytes uint64, ok bool) {
	if r := active.Load(); r != nil && !start.IsZero() {
		r.record(stage, start, time.Now(), bytes, ok, 0)
	}
}

func Transferred(pts int64) {
	if r := active.Load(); r != nil {
		now := time.Now()
		r.record(Transfer, now, now, 0, true, pts)
	}
}

func Framebuffer(w, h int) {
	if r := active.Load(); r != nil {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.start.IsZero() || !r.end.IsZero() {
			return
		}
		if r.width == 0 {
			r.width, r.height = w, h
		} else if r.width != w || r.height != h {
			r.geometryChanged = true
		}
	}
}
