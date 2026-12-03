//go:build amd64 && mygo_mfgpudiag && !mygo_measure58 && !mygo_measure60

package video

import (
	"errors"
	"fmt"
	"runtime"
	"time"
	"unsafe"

	"github.com/egoist/mygo/internal/gpu/d3d11/device"
	"github.com/egoist/mygo/internal/media"
	"github.com/egoist/mygo/internal/mfgpuownership"
	"github.com/egoist/mygo/internal/mfownedperf"
	"github.com/egoist/mygo/internal/scene"
)

var gpuResource = guid{0x035f3ab4, 0x482e, 0x4e50, [8]byte{0xb4, 0x1f, 0x8a, 0x7f, 0x8b, 0xd8, 0x96, 0x0b}}
var gpuDevice1 = guid{0xa04bfb29, 0x08ef, 0x43d6, [8]byte{0xa4, 0x9c, 0xa9, 0xbd, 0xbd, 0xcb, 0xe6, 0x86}}
var gpuTexture2D = guid{0x6f15aaf2, 0xd208, 0x4e89, [8]byte{0x9a, 0xb4, 0x48, 0x95, 0x35, 0xd3, 0x4f, 0x9c}}

var errGPUFixture = errors.New("diagnostic GPU frame ownership failed")

type gpuSource struct{ texture, key uintptr }

type gpuOwner struct {
	input                       mfgpuownership.Input
	stop                        <-chan struct{}
	hold                        func(<-chan struct{})
	pts                         int64
	seekAt                      time.Duration
	seeking                     bool
	device, ctx, device1, event uintptr
	sources                     map[uint64]gpuSource
	picture                     media.Picture
}

func (g *gpuOwner) fail() { g.input.Fail() }

func (g *gpuOwner) heldTransfer() {
	if g.hold != nil {
		g.hold(g.stop)
	}
}

func gpuQI(obj uintptr, id *guid) (uintptr, error) {
	var next uintptr
	if hr := call(obj, comQueryInterface, uintptr(unsafe.Pointer(id)), uintptr(unsafe.Pointer(&next))); hr != 0 || next == 0 {
		free(&next)
		return 0, fmt.Errorf("GPU QueryInterface: %#x", uint32(hr))
	}
	return next, nil
}

func (g *gpuOwner) initialize(w, h int) error {
	if g.device != 0 {
		if w != g.input.Width || h != g.input.Height {
			return errGPUFixture
		}
		return nil
	}
	if w <= 0 || h <= 0 || w > 1920 || h > 1080 {
		return errGPUFixture
	}
	var err error
	if g.device, g.ctx, err = device.NewOnGPU(); err != nil {
		return err
	}
	if g.device1, err = gpuQI(g.device, &gpuDevice1); err != nil {
		return err
	}
	var desc [2]uint32 // D3D11_QUERY_EVENT
	if hr := call(g.device, 24, uintptr(unsafe.Pointer(&desc)), uintptr(unsafe.Pointer(&g.event))); hr != 0 || g.event == 0 {
		return fmt.Errorf("GPU CreateQuery: %#x", uint32(hr))
	}
	for i := range g.input.Resources {
		res, err := g.shared(w, h)
		if err != nil {
			return err
		}
		g.input.Resources[i] = res
	}
	g.input.Width, g.input.Height = w, h
	g.sources = make(map[uint64]gpuSource, ringSize)
	g.picture = media.Picture{Surface: scene.NewMFGPUSurface(&g.input), W: w, H: h}
	return nil
}

func (g *gpuOwner) shared(w, h int) (*mfgpuownership.Resource, error) {
	const sharedLegacy, shaderResource, bgra = 2, 8, 87
	d := texture2DDesc{Width: uint32(w), Height: uint32(h), MipLevels: 1, ArraySize: 1,
		Format: bgra, SampleCount: 1, BindFlags: shaderResource, MiscFlags: sharedLegacy}
	var tex uintptr
	if hr := call(g.device, devCreateTexture2D, uintptr(unsafe.Pointer(&d)), 0, uintptr(unsafe.Pointer(&tex))); hr != 0 || tex == 0 {
		free(&tex)
		return nil, fmt.Errorf("GPU shared texture: %#x", uint32(hr))
	}
	res, err := gpuQI(tex, &gpuResource)
	if err != nil {
		free(&tex)
		return nil, err
	}
	defer free(&res)
	var handle uintptr
	if hr := call(res, 8, uintptr(unsafe.Pointer(&handle))); hr != 0 || handle == 0 {
		free(&tex)
		return nil, fmt.Errorf("GPU legacy handle: %#x", uint32(hr))
	}
	resource := &mfgpuownership.Resource{Handle: handle, Texture: tex}
	// A legacy handle is valid while an originating reference survives.
	// Release the free-threaded resource after all Go aliases have gone.
	runtime.AddCleanup(resource, func(p uintptr) { free(&p) }, tex)
	return resource, nil
}

func (g *gpuOwner) openSource(surface *scene.Surface) (gpuSource, error) {
	if src, ok := g.sources[surface.NativeID]; ok {
		return src, nil
	}
	if len(g.sources) == ringSize {
		return gpuSource{}, errGPUFixture
	}
	var src gpuSource
	const openSharedResource1 = 48
	if hr := call(g.device1, openSharedResource1, surface.Native, uintptr(unsafe.Pointer(&gpuTexture2D)), uintptr(unsafe.Pointer(&src.texture))); hr != 0 || src.texture == 0 {
		free(&src.texture)
		return gpuSource{}, fmt.Errorf("GPU open MF texture: %#x", uint32(hr))
	}
	var err error
	src.key, err = gpuQI(src.texture, &iidIDXGIKeyedMutex)
	if err != nil {
		free(&src.texture)
		return gpuSource{}, err
	}
	g.sources[surface.NativeID] = src
	return src, nil
}

func (g *gpuOwner) copy(pic media.Picture, generation uint64) (bool, error) {
	if pic.Surface == nil || pic.Surface.Native == 0 {
		return false, errGPUFixture
	}
	if err := g.initialize(pic.W, pic.H); err != nil {
		return false, err
	}
	id, ok := g.input.BeginWriteAt(generation)
	if !ok {
		mfownedperf.Mark(mfownedperf.Drop)
		return false, nil
	}
	started := mfownedperf.Stamp()
	src, err := g.openSource(pic.Surface)
	if err != nil {
		return false, err
	}
	const gpuCopy, gpuEnd, gpuGet, gpuFlush, deviceRemoved = 47, 28, 29, 111, 39
	if hr := call(src.key, keyedAcquireSync, 0, 100); hr != 0 {
		return false, fmt.Errorf("GPU bridge acquire: %#x", uint32(hr))
	}
	res := g.input.Resources[id.Slot]
	defer runtime.KeepAlive(res)
	call(g.ctx, gpuCopy, res.Texture, src.texture)
	call(g.ctx, gpuEnd, g.event)
	call(g.ctx, gpuFlush)
	limit := time.Now().Add(2 * time.Second)
	for {
		var ready int32
		hr := call(g.ctx, gpuGet, g.event, uintptr(unsafe.Pointer(&ready)), 4, 1)
		if reason := call(g.device, deviceRemoved); reason != 0 {
			return false, fmt.Errorf("GPU bridge removed: %#x", uint32(reason))
		}
		if hr == 0 && ready != 0 {
			break
		}
		if hr != 0 && hr != 1 || time.Now().After(limit) {
			return false, fmt.Errorf("GPU bridge completion: %#x", uint32(hr))
		}
		time.Sleep(time.Millisecond)
	}
	if hr := call(src.key, keyedReleaseSync, 0); hr != 0 {
		return false, fmt.Errorf("GPU bridge release: %#x", uint32(hr))
	}
	mfownedperf.Done(mfownedperf.Bridge, started, true)
	return g.input.Written(id), nil
}

func (g *gpuOwner) close() {
	for _, src := range g.sources {
		free(&src.key)
		free(&src.texture)
	}
	g.sources = nil
	free(&g.event)
	free(&g.ctx)
	free(&g.device1)
	free(&g.device)
}
