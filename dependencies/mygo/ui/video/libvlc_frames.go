//go:build mygo_libvlc && (windows || linux) && (amd64 || arm64)

package video

import (
	"encoding/binary"
	"errors"
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/ebitengine/purego"
)

type vlcPicture struct {
	w, h  int
	seq   uint64
	y, uv []byte
}

type vlcVout struct {
	engine *vlcEngine
	w, h   int
	pitch  [3]int
	planes [3][]byte
	pin    runtime.Pinner
}

var (
	vlcIDs      atomic.Uintptr
	vlcSessions sync.Map // uintptr to *vlcEngine
	vlcVouts    sync.Map // uintptr to *vlcVout
)

func nextVLCID() uintptr { return vlcIDs.Add(1) }

type vlcCallbackPointers struct{ setup, cleanup, lock, display uintptr }

var vlcCallbacks = sync.OnceValue(func() vlcCallbackPointers {
	return vlcCallbackPointers{
		setup:   purego.NewCallback(vlcSetupPicture),
		cleanup: purego.NewCallback(vlcCleanupPicture),
		lock:    purego.NewCallback(vlcLockPicture),
		display: purego.NewCallback(vlcDisplayPicture),
	}
})

func vlcSetupPicture(opaque *uintptr, chroma *[4]byte, w, h *uint32, pitch, lines *[5]uint32) uintptr {
	value, ok := vlcSessions.Load(*opaque)
	if !ok {
		return 0
	}
	e := value.(*vlcEngine)
	if *w == 0 || *h == 0 || *w > 4096 || *h > 4096 {
		e.fail(errors.New("LibVLC: unsupported video dimensions"))
		return 0
	}
	*chroma = [4]byte{'I', '4', '2', '0'}
	pitch[0], lines[0] = (*w+31)&^31, (*h+31)&^31
	pitch[1], lines[1] = ((*w+1)/2+31)&^31, ((*h+1)/2+31)&^31
	pitch[2], lines[2] = pitch[1], lines[1]
	ySize, cSize := int(pitch[0]*lines[0]), int(pitch[1]*lines[1])
	size := ySize + 2*cSize
	storage := make([]byte, size+31)
	offset := int(-uintptr(unsafe.Pointer(&storage[0])) & 31)
	pixels := storage[offset : offset+size]
	v := &vlcVout{
		engine: e, w: int(*w), h: int(*h),
		pitch:  [3]int{int(pitch[0]), int(pitch[1]), int(pitch[2])},
		planes: [3][]byte{pixels[:ySize], pixels[ySize : ySize+cSize], pixels[ySize+cSize:]},
	}
	v.pin.Pin(&pixels[0])
	id := nextVLCID()
	vlcVouts.Store(id, v)
	e.mu.Lock()
	e.format = id
	e.mu.Unlock()
	*opaque = id
	return 1
}

func vlcCleanupPicture(id uintptr) uintptr {
	if value, ok := vlcVouts.LoadAndDelete(id); ok {
		v := value.(*vlcVout)
		v.engine.mu.Lock()
		if v.engine.format == id {
			v.engine.format = 0
		}
		v.engine.mu.Unlock()
		v.pin.Unpin()
	}
	return 0
}

func vlcLockPicture(id uintptr, planes *[5]unsafe.Pointer) uintptr {
	// VLC 3.0's vmem owns the sequence lock/write/display/cleanup for this
	// output. The other two planes are unused for I420.
	*planes = [5]unsafe.Pointer{}
	if value, ok := vlcVouts.Load(id); ok {
		v := value.(*vlcVout)
		for i := range v.planes {
			planes[i] = unsafe.Pointer(&v.planes[i][0])
		}
	}
	return 0
}

func vlcDisplayPicture(id, _ uintptr) uintptr {
	value, ok := vlcVouts.Load(id)
	if !ok {
		return 0
	}
	v := value.(*vlcVout)
	e := v.engine
	e.mu.Lock()
	if e.format != id {
		e.mu.Unlock()
		return 0
	}
	e.displays++
	f := &e.latest
	v.copyNV12(f)
	f.seq = e.displays
	wake, blocked := e.wake, e.blocked
	e.mu.Unlock()
	if !blocked && wake != nil {
		wake()
	}
	return 0
}

func (v *vlcVout) copyNV12(dst *vlcPicture) {
	w, h := v.w, v.h
	cw, ch := (w+1)/2, (h+1)/2
	dst.w, dst.h = w, h
	dst.y = resizeVLCPlane(dst.y, w*h)
	dst.uv = resizeVLCPlane(dst.uv, cw*ch*2)
	for y := range h {
		copy(dst.y[y*w:][:w], v.planes[0][y*v.pitch[0]:])
	}
	for y := range ch {
		u := v.planes[1][y*v.pitch[1]:][:cw]
		vv := v.planes[2][y*v.pitch[2]:][:cw]
		out := dst.uv[y*2*cw:][:2*cw]
		x := 0
		for ; x+4 <= cw; x += 4 {
			binary.LittleEndian.PutUint64(out[2*x:], uint64(u[x])|uint64(vv[x])<<8|uint64(u[x+1])<<16|uint64(vv[x+1])<<24|
				uint64(u[x+2])<<32|uint64(vv[x+2])<<40|uint64(u[x+3])<<48|uint64(vv[x+3])<<56)
		}
		for ; x < cw; x++ {
			out[2*x], out[2*x+1] = u[x], vv[x]
		}
	}
}

func resizeVLCPlane(dst []byte, size int) []byte {
	if cap(dst) < size {
		return make([]byte, size)
	}
	return dst[:size]
}
