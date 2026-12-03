//go:build amd64 && mygo_mfgpudiag && !mygo_measure58 && !mygo_measure60

package d3d11

import (
	"errors"
	"fmt"
	"runtime"
	"time"
	"unsafe"

	"github.com/egoist/mygo/internal/mfgpuownership"
	"github.com/egoist/mygo/internal/mfownedperf"
	"github.com/egoist/mygo/internal/scene"
)

type mfGPUView struct {
	input       *mfgpuownership.Input
	shared      [mfgpuownership.Slots]uintptr
	dest        [2]texture
	shown       int
	query       uintptr
	reader      mfgpuownership.Reader
	visible     mfgpuownership.Ticket
	requested   time.Time
	launchFrame uint64
	occluded    bool
}

func (r *Renderer) SetOccluded(hidden bool) { r.mfGPU.occluded = hidden }

func (r *Renderer) mfCopyView(img *scene.Image) (uintptr, bool) {
	if img.Surface == nil || img.Surface.MFInput == nil {
		return 0, false
	}
	g := &r.mfGPU
	if g.input != img.Surface.MFInput || g.visible.Serial == 0 || g.input.Visible() != g.visible {
		return 0, true
	}
	return g.dest[g.shown].srv, true
}

func (r *Renderer) releaseMFCopies() {
	g := &r.mfGPU
	if g.input != nil {
		g.input.Fail()
	}
	for i := range g.shared {
		free(&g.shared[i])
	}
	for i := range g.dest {
		freeTexture(&g.dest[i])
	}
	free(&g.query)
	*g = mfGPUView{occluded: g.occluded}
}

// pumpMFCopy runs once after resize and before either damage early return.
// Starting a private copy attaches a single normal submission to this pass;
// polling an in-flight copy adds neither damage nor a new submission.
func (r *Renderer) pumpMFCopy(s *scene.Scene) (bool, error) {
	g := &r.mfGPU
	if g.occluded || r.hwnd == 0 {
		return false, nil
	}
	var img *scene.Image
	for i := range s.Ops {
		op := &s.Ops[i]
		if op.Image != nil && op.Image.Surface != nil && op.Image.Surface.MFInput != nil {
			img = op.Image
			break // one generated video/window in this experiment
		}
	}
	force := false
	if g.reader.Pending() {
		var done int32
		hr := call(r.ctx, ctxGetData, g.query, uintptr(unsafe.Pointer(&done)), 4, 1) // DONOTFLUSH
		if reason := call(r.device, 39); reason != 0 {
			hr = reason
		}
		switch {
		case hr == 0 && done != 0:
			mfownedperf.Done(mfownedperf.ReaderCopy, g.requested, true)
			if id, adopted := g.reader.Complete(&g.input.Queue); adopted {
				mfownedperf.Mark(mfownedperf.Adopt)
				g.shown = 1 - g.shown
				g.visible = id
				if img != nil && img.Surface.MFInput == g.input {
					img.Changed()
					force = true
				}
			}
		case hr != 0 && hr != 1 || time.Since(g.requested) > 2*time.Second:
			g.input.Fail()
			return false, fmt.Errorf("diagnostic DXGI private copy did not complete: %#x", uint32(hr))
		}
	}
	if g.input != nil && g.visible.Serial != 0 && g.input.Visible() != g.visible {
		g.visible = mfgpuownership.Ticket{}
		force = true // Remove the retired generation from the back buffer.
	}
	if img == nil {
		return force, nil
	}
	input := img.Surface.MFInput
	if input.Failed() {
		return force, nil
	}
	if g.input != input {
		if g.reader.Pending() {
			return force, nil
		} // old input still owns its source lease
		r.releaseMFCopies()
		g.input = input
		if r.dev.warp {
			input.Fail()
			return false, errors.New("diagnostic GPU copy requires hardware rendering")
		}
		var queryDesc [2]uint32 // D3D11_QUERY_EVENT
		if hr := call(r.device, devCreateQuery, uintptr(unsafe.Pointer(&queryDesc)), uintptr(unsafe.Pointer(&g.query))); hr != 0 || g.query == 0 {
			input.Fail()
			return false, fmt.Errorf("diagnostic DXGI query: %#x", uint32(hr))
		}
		for i := range g.dest {
			if err := r.newTarget(&g.dest[i], input.Width, input.Height, false); err != nil {
				input.Fail()
				return false, err
			}
			if g.dest[i].tex == 0 || g.dest[i].srv == 0 {
				input.Fail()
				return false, errors.New("diagnostic DXGI private texture unavailable")
			}
		}
	}
	if g.reader.Pending() {
		return force, nil
	}
	id, ok := g.reader.Begin(&input.Queue)
	if !ok {
		return force, nil
	}
	if g.shared[id.Slot] == 0 {
		res := input.Resources[id.Slot]
		const openSharedResource = 28
		hr := call(r.device, openSharedResource, res.Handle, uintptr(unsafe.Pointer(&iidID3D11Texture2D)), uintptr(unsafe.Pointer(&g.shared[id.Slot])))
		runtime.KeepAlive(res)
		if hr != 0 || g.shared[id.Slot] == 0 {
			input.Fail()
			return false, fmt.Errorf("diagnostic DXGI shared open: %#x", uint32(hr))
		}
		var d texture2DDesc
		call(g.shared[id.Slot], 10, uintptr(unsafe.Pointer(&d))) // GetDesc
		if d.Width != uint32(input.Width) || d.Height != uint32(input.Height) || d.Format != formatB8G8R8A8Unorm || d.SampleCount != 1 || d.SampleQuality != 0 || d.MipLevels != 1 || d.ArraySize != 1 {
			input.Fail()
			return false, errors.New("diagnostic DXGI resource mismatch")
		}
	}
	const copyResource = 47
	call(r.ctx, copyResource, g.dest[1-g.shown].tex, g.shared[id.Slot])
	call(r.ctx, ctxEnd, g.query)
	g.requested = time.Now()
	g.launchFrame = r.frame
	mfownedperf.Mark(mfownedperf.ForceSubmission)
	return true, nil // normal draw and Present even with no scene damage
}

func (r *Renderer) noteMFEmptySubmission() {
	if r.mfGPU.reader.Pending() && r.mfGPU.launchFrame == r.frame {
		mfownedperf.Mark(mfownedperf.EmptySubmission)
	}
}
