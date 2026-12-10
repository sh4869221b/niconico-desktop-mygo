//go:build mygo_experiment_mpv

package video

import (
	"time"
	"unsafe"
)

// probeFixtureMarker runs only on the producer while its keyed mutex is held.
// At most two attempts per old HLS colour or sixteen per 720p phase. Copying a single known texel is diagnostic
// evidence of content in the target, independent of the render return code.
func (e *mpvEngine) probeFixtureMarker(f *sharedFrame, startedAfterSeek bool) {
	e.mu.Lock()
	s := e.stats
	readyAfterSeek := s.GPU.SeekConfirmed && !e.seekPending && !e.seeking && s.Rendered > e.seekWrites
	e.mu.Unlock()
	phase, limit := -1, uint8(2)
	if e.gpuFixture && f.w == 1280 && f.h == 720 {
		limit = 16
		fraction := s.Position % time.Second
		switch {
		case !s.GPU.SeekIssued && !s.GPU.Maroon && s.Position > 300*time.Millisecond && fraction > 250*time.Millisecond && fraction < 750*time.Millisecond:
			phase = 0
		case startedAfterSeek && !s.GPU.Flash:
			// The GUI paused and sought to a known white frame. mpv's
			// position notification can precede or follow this GPU write.
			// The GUI independently requires the paused clock/restart
			// at the target before it accepts the marker and resumes.
			phase = 1
		case readyAfterSeek && s.GPU.Flash && !s.GPU.MaroonAfterSeek && s.Position >= 12200*time.Millisecond && fraction > 250*time.Millisecond && fraction < 800*time.Millisecond:
			phase = 2
		}
	} else if !e.gpuFixture && f.w == 160 && f.h == 90 {
		switch {
		case s.Position >= 500*time.Millisecond && s.Position < 1500*time.Millisecond && !s.MarkerRed:
			phase = 0
		case s.Position >= 3*time.Second && s.Position < 4*time.Second && !s.MarkerBlue:
			phase = 1
		}
	}
	if phase < 0 || e.markerAttempts[phase] >= limit || (!e.gpuFixture || phase != 1) && e.lastMarkerPosition[phase] == s.Position {
		return
	}
	e.lastMarkerPosition[phase] = s.Position
	e.markerAttempts[phase]++
	e.mu.Lock()
	e.stats.GPU.ProbeAttempts++
	e.mu.Unlock()
	pixel, ok := e.fixturePixel(f)
	if !ok {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.stats.GPU.ProbeReadBytes += 4
	if e.gpuFixture {
		maroon := pixel[2] >= 95 && pixel[2] <= 165 && pixel[0] < 45 && pixel[1] < 45
		white := pixel[0] > 200 && pixel[1] > 200 && pixel[2] > 200
		switch {
		case phase == 0 && maroon:
			e.stats.GPU.Maroon = true
		case phase == 1 && white:
			e.stats.GPU.Flash = true
		case phase == 2 && maroon:
			e.stats.GPU.MaroonAfterSeek = true
		}
		return
	}
	if phase == 0 {
		e.stats.MarkerRed = pixel[2] > 160 && pixel[0] < 90 && pixel[1] < 90
	} else {
		e.stats.MarkerBlue = pixel[0] > 160 && pixel[2] < 90 && pixel[1] < 90
	}
}

// fixturePixel copies one generated texel while the producer holds the slot.
func (e *mpvEngine) fixturePixel(f *sharedFrame) ([4]byte, bool) {
	desc := texture2DDesc{Width: 1, Height: 1, MipLevels: 1, ArraySize: 1, Format: 87, SampleCount: 1, Usage: 3, CPUAccessFlags: 0x20000}
	var stage uintptr
	if failed(call(e.dev, devCreateTexture2D, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&stage)))) {
		return [4]byte{}, false
	}
	defer free(&stage)
	box := [6]uint32{8, 8, 0, 9, 9, 1}
	const copySubresourceRegion = 46
	call(e.ctx, copySubresourceRegion, stage, 0, 0, 0, 0, f.tex, 0, uintptr(unsafe.Pointer(&box)))
	var mapped struct {
		data                 uintptr
		rowPitch, depthPitch uint32
	}
	if failed(call(e.ctx, ctxMap, stage, 0, 1, 0, uintptr(unsafe.Pointer(&mapped)))) {
		return [4]byte{}, false
	}
	defer call(e.ctx, ctxUnmap, stage, 0)
	if mapped.data == 0 || mapped.rowPitch < 4 {
		return [4]byte{}, false
	}
	return *(*[4]byte)(cptr(mapped.data)), true
}

// Wall-time sampling remains active if the demux cursor rewinds or sticks.
// A missed phase remains unobserved. Never use this probe on service media.
func (e *mpvEngine) probeEpoch(f *sharedFrame) int {
	if f.w != 1280 || f.h != 720 {
		return -1
	}
	now := time.Now()
	if e.epochStart.IsZero() {
		e.epochStart = now
	}
	if now.Sub(e.epochLast) < 250*time.Millisecond {
		return -1
	}
	e.mu.Lock()
	if e.stats.Epochs.Attempts >= 64 {
		e.mu.Unlock()
		return -1
	}
	e.stats.Epochs.Attempts++
	e.mu.Unlock()
	e.epochLast = now
	p, ok := e.fixturePixel(f)
	if !ok {
		return -1
	}
	e.mu.Lock()
	e.stats.Epochs.ReadBytes += 4
	e.mu.Unlock()
	return MPVEpochColor(p)
}
