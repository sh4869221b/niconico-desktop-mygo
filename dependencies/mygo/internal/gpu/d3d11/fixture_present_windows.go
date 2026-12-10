//go:build mygo_avsync_fixture && (amd64 || arm64)

package d3d11

import (
	"syscall"
	"time"
	"unsafe"

	"github.com/egoist/mygo/internal/scene"
)

type FixturePicture struct {
	Image, Version uint64
	Position       time.Duration
	Flash          bool
}

type fixturePresentState struct {
	picture FixturePicture
	observe func(FixturePicture, int64, int64)
}

var fixturePresent struct {
	picture func(*scene.Scene) FixturePicture
	observe func(FixturePicture, int64, int64)
}

var (
	fixtureKernel         = syscall.NewLazyDLL("kernel32.dll")
	fixtureQPC            = fixtureKernel.NewProc("QueryPerformanceCounter")
	fixtureFrequency      = fixtureKernel.NewProc("QueryPerformanceFrequency")
	fixtureTicksPerSecond = func() int64 {
		var frequency int64
		fixtureFrequency.Call(uintptr(unsafe.Pointer(&frequency)))
		return frequency
	}()
)

// FixtureQPC uses the same timebase and 100 ns units as WASAPI GetBuffer.
func FixtureQPC() int64 {
	var ticks int64
	f := fixtureTicksPerSecond
	if ok, _, _ := fixtureQPC.Call(uintptr(unsafe.Pointer(&ticks))); ok == 0 || f <= 0 {
		return 0
	}
	return ticks/f*10_000_000 + ticks%f*10_000_000/f
}

// ObserveFixturePresent is installed and removed on the UI thread. observe
// may be called from the DXGI worker when a Present is moved off that thread.
func ObserveFixturePresent(picture func(*scene.Scene) FixturePicture, observe func(FixturePicture, int64, int64)) {
	fixturePresent.picture, fixturePresent.observe = picture, observe
}

func (r *Renderer) fixtureDraw(s *scene.Scene) {
	if fixturePresent.picture == nil {
		r.fixture = fixturePresentState{}
		return
	}
	r.fixture = fixturePresentState{fixturePresent.picture(s), fixturePresent.observe}
}

func (f fixturePresentState) present(swapChain, sync, flags uintptr, params *presentParameters) uintptr {
	if f.picture.Image == 0 || f.observe == nil {
		return presentCall(swapChain, sync, flags, params)
	}
	before := FixtureQPC()
	hr := presentCall(swapChain, sync, flags, params)
	// S_OK certifies submission to DXGI. An occluded or refused buffer
	// must never contribute a timestamp to the fixture.
	if hr == 0 {
		f.observe(f.picture, before, FixtureQPC())
	}
	return hr
}
