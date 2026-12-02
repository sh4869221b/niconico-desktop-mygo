//go:build windows && (amd64 || arm64)

package video

import (
	"runtime"
	"sync/atomic"
	"syscall"
	"unsafe"

	"github.com/egoist/mygo/internal/scene"
)

var lastShared atomic.Uint64

// sharedFrame is a texture of the ring, and its surface.
type sharedFrame struct {
	tex, mutex uintptr
	surface    *scene.Surface
	w, h       int
}

// allocate makes f a w×h texture in BGRA that the engine converts into
// and the window's device opens, by an NT handle, with a keyed mutex.
func (f *sharedFrame) allocate(dev uintptr, w, h int) bool {
	const (
		formatB8G8R8A8Unorm  = 87
		usageDefault         = 0
		bindShaderResource   = 0x8
		bindRenderTarget     = 0x20
		miscSharedKeyedMutex = 0x100
		miscSharedNTHandle   = 0x800
		sharedRead           = 0x80000000
		sharedWrite          = 1
	)
	desc := texture2DDesc{Width: uint32(w), Height: uint32(h), MipLevels: 1, ArraySize: 1, Format: formatB8G8R8A8Unorm, SampleCount: 1,
		Usage: usageDefault, BindFlags: bindShaderResource | bindRenderTarget, MiscFlags: miscSharedKeyedMutex | miscSharedNTHandle}
	if failed(call(dev, devCreateTexture2D, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&f.tex)))) {
		f.tex = 0
		return false
	}
	var res, handle uintptr
	if failed(call(f.tex, comQueryInterface, uintptr(unsafe.Pointer(&iidIDXGIKeyedMutex)), uintptr(unsafe.Pointer(&f.mutex)))) ||
		failed(call(f.tex, comQueryInterface, uintptr(unsafe.Pointer(&iidIDXGIResource1)), uintptr(unsafe.Pointer(&res)))) {
		f.release()
		return false
	}
	hr := call(res, resourceCreateSharedHandle, 0, sharedRead|sharedWrite, 0, uintptr(unsafe.Pointer(&handle)))
	free(&res)
	if failed(hr) {
		f.release()
		return false
	}
	f.w, f.h = w, h
	f.surface = &scene.Surface{Format: scene.SurfaceBGRA, Native: handle, NativeID: lastShared.Add(1)}
	// The handle stays open while anything shows the surface: a renderer
	// opens it as it first draws it.
	runtime.AddCleanup(f.surface, func(h uintptr) { syscall.CloseHandle(syscall.Handle(h)) }, handle)
	return true
}

func (f *sharedFrame) release() {
	free(&f.mutex)
	free(&f.tex)
	f.surface = nil
}

type textureReadback struct {
	tex  uintptr
	w, h int
}

// rgba copies the shared frame into premultiplied RGBA through a staging texture.
func (r *textureReadback) rgba(dev, ctx uintptr, f *sharedFrame, dst []byte) []byte {
	if f.tex == 0 {
		return nil
	}
	w, h := f.w, f.h
	if r.tex == 0 || r.w != w || r.h != h {
		free(&r.tex)
		const usageStaging, cpuAccessRead = 3, 0x20000
		desc := texture2DDesc{Width: uint32(w), Height: uint32(h), MipLevels: 1, ArraySize: 1, Format: 87, SampleCount: 1,
			Usage: usageStaging, CPUAccessFlags: cpuAccessRead}
		if failed(call(dev, devCreateTexture2D, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&r.tex)))) {
			r.tex = 0
			return nil
		}
		r.w, r.h = w, h
	}
	if hr := call(f.mutex, keyedAcquireSync, 0, 1000); failed(hr) || hr == 0x102 {
		return nil
	}
	call(ctx, ctxCopyResource, r.tex, f.tex)
	call(f.mutex, keyedReleaseSync, 0)
	var mapped struct {
		data               uintptr
		rowPitch, depthPit uint32
	}
	const mapRead = 1
	if failed(call(ctx, ctxMap, r.tex, 0, mapRead, 0, uintptr(unsafe.Pointer(&mapped)))) {
		return nil
	}
	defer call(ctx, ctxUnmap, r.tex, 0)
	n := 4 * w * h
	if cap(dst) < n {
		dst = make([]byte, n)
	}
	dst = dst[:n]
	src := unsafe.Slice((*byte)(cptr(mapped.data)), int(mapped.rowPitch)*h)
	for y := range h {
		row, out := src[y*int(mapped.rowPitch):][:4*w], dst[4*w*y:][:4*w]
		for x := 0; x < 4*w; x += 4 {
			out[x], out[x+1], out[x+2], out[x+3] = row[x+2], row[x+1], row[x], 255
		}
	}
	return dst
}
