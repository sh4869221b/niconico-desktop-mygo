//go:build windows && (amd64 || arm64) && mygo_mf_handoff_probe

package video

import (
	"fmt"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"github.com/egoist/mygo/internal/gpu/d3d11/device"
	"github.com/egoist/mygo/internal/scene"
)

// This fixture uses two devices and no Media Foundation engine or media.
// The writer actually owns DXGI's key whilst the consumer borrows the
// previously complete slot. Native results must be interpreted as exact S_OK.
func TestMFHandoffWindowsKeepsSeparateSlotDuringKeyedWriterHold(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	rendererDevice, rendererContext, err := device.NewOnGPU()
	if err != nil {
		t.Skipf("hardware D3D11 device unavailable: %v", err)
	}
	defer free(&rendererDevice)
	defer free(&rendererContext)

	var m mfHandoffProbe
	if !m.start(0) {
		t.Fatal("could not install the fixture's initially visible frame")
	}
	ticket, ok := m.reserve()
	if !ok || ticket.slot != 1 {
		t.Fatal("expected a slot separate from the visible frame")
	}
	type opening struct {
		surfaces [2]*scene.Surface
		err      error
	}
	opened := make(chan opening, 1)
	allowRelease, consumerDone, writerDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
	result := make(chan error, 1)
	go func() {
		defer close(writerDone)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		dev, ctx, err := device.NewOnGPU()
		if err != nil {
			opened <- opening{err: err}
			return
		}
		defer free(&dev)
		defer free(&ctx)
		owner := &mfEngine{dev: dev}
		var surfaces [2]*scene.Surface
		for i := range surfaces {
			if !owner.newShared(&owner.ring[i], 16, 16) {
				opened <- opening{err: fmt.Errorf("create shared texture %d", i)}
				return
			}
			defer owner.freeFrame(&owner.ring[i])
			surfaces[i] = owner.ring[i].surface
		}
		mutex := owner.ring[ticket.slot].mutex
		if hr := call(mutex, keyedAcquireSync, 0, 0); hr != 0 {
			opened <- opening{err: fmt.Errorf("writer acquisition HRESULT %#x", uint32(hr))}
			return
		}
		opened <- opening{surfaces: surfaces}
		<-allowRelease
		hr := call(mutex, keyedReleaseSync, 0)
		if !m.complete(ticket, 200*time.Millisecond, true, hr == 0) {
			result <- fmt.Errorf("writer release was not published: %#x", uint32(hr))
		} else {
			result <- nil
		}
		<-consumerDone
	}()
	released := false
	defer func() {
		if !released {
			close(allowRelease)
		}
		close(consumerDone)
		<-writerDone
	}()
	start := <-opened
	if start.err != nil {
		t.Fatal(start.err)
	}
	var rendererDevice1 uintptr
	defer free(&rendererDevice1)
	iidID3D11Device1 := guid{0xa04bfb29, 0x08ef, 0x43d6, [8]byte{0xa4, 0x9c, 0xa9, 0xbd, 0xbd, 0xcb, 0xe6, 0x86}}
	if hr := call(rendererDevice, comQueryInterface, uintptr(unsafe.Pointer(&iidID3D11Device1)),
		uintptr(unsafe.Pointer(&rendererDevice1))); hr != 0 {
		t.Fatalf("ID3D11Device1: %#x", uint32(hr))
	}
	const openSharedResource1 = 48
	iidID3D11Texture2D := guid{0x6f15aaf2, 0xd208, 0x4e89, [8]byte{0x9a, 0xb4, 0x48, 0x95, 0x35, 0xd3, 0x4f, 0x9c}}
	var textures, mutexes [2]uintptr
	for i, surface := range start.surfaces {
		defer free(&textures[i])
		defer free(&mutexes[i])
		if hr := call(rendererDevice1, openSharedResource1, surface.Native, uintptr(unsafe.Pointer(&iidID3D11Texture2D)),
			uintptr(unsafe.Pointer(&textures[i]))); hr != 0 {
			t.Fatalf("open shared texture %d: %#x", i, uint32(hr))
		}
		if hr := call(textures[i], comQueryInterface, uintptr(unsafe.Pointer(&iidIDXGIKeyedMutex)),
			uintptr(unsafe.Pointer(&mutexes[i]))); hr != 0 {
			t.Fatalf("renderer keyed mutex %d: %#x", i, uint32(hr))
		}
	}
	check := func(wantSlot int, wantChanged bool) {
		t.Helper()
		frame, changed := m.borrow()
		defer m.release(frame)
		if frame.ticket.serial == 0 || frame.ticket.slot != wantSlot || changed != wantChanged {
			t.Fatalf("borrowed the wrong slot: %+v, changed=%t", frame, changed)
		}
		mutex := mutexes[frame.ticket.slot]
		if hr := call(mutex, keyedAcquireSync, 0, 0); hr != 0 {
			t.Fatalf("visible slot blocked: %#x", uint32(hr))
		}
		if hr := call(mutex, keyedReleaseSync, 0); hr != 0 {
			t.Fatalf("visible slot release: %#x", uint32(hr))
		}
	}
	const waitTimeout = 0x102
	if hr := call(mutexes[ticket.slot], keyedAcquireSync, 0, 0); hr != waitTimeout {
		if hr == 0 {
			call(mutexes[ticket.slot], keyedReleaseSync, 0)
		}
		t.Fatalf("stalled slot should be owned by the producer: %#x", uint32(hr))
	}
	for range 12 {
		check(0, false)
	}
	close(allowRelease)
	released = true
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	check(ticket.slot, true)
	runtime.KeepAlive(start.surfaces)
}
