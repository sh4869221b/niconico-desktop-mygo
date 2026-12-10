//go:build mygo_experiment_mpv

package video

import (
	"time"
	"unsafe"
)

// probeFixtureMarker runs only on the producer while its keyed mutex is held.
// At most two attempts per colour. Copying a single known texel is diagnostic
// evidence of content in the target, independent of the render return code.
func (e *mpvEngine) probeFixtureMarker(f *sharedFrame) {
	if f.w != 160 || f.h != 90 {
		return
	}
	e.mu.Lock()
	s := e.stats
	e.mu.Unlock()
	phase := 0
	switch {
	case s.Position >= 500*time.Millisecond && s.Position < 1500*time.Millisecond && !s.MarkerRed:
	case s.Position >= 3*time.Second && s.Position < 4*time.Second && !s.MarkerBlue:
		phase = 1
	default:
		return
	}
	if e.markerAttempts[phase] >= 2 {
		return
	}
	e.markerAttempts[phase]++
	desc := texture2DDesc{Width: 1, Height: 1, MipLevels: 1, ArraySize: 1, Format: 87, SampleCount: 1, Usage: 3, CPUAccessFlags: 0x20000}
	var stage uintptr
	if failed(call(e.dev, devCreateTexture2D, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&stage)))) {
		return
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
		return
	}
	defer call(e.ctx, ctxUnmap, stage, 0)
	if mapped.data == 0 || mapped.rowPitch < 4 {
		return
	}
	pixel := *(*[4]byte)(cptr(mapped.data))
	e.mu.Lock()
	defer e.mu.Unlock()
	if phase == 0 {
		e.stats.MarkerRed = pixel[2] > 160 && pixel[0] < 90 && pixel[1] < 90
	} else {
		e.stats.MarkerBlue = pixel[0] > 160 && pixel[2] < 90 && pixel[1] < 90
	}
}
