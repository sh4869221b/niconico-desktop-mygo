//go:build mygo_compare_output

package d3d11

import (
	"unsafe"

	"github.com/egoist/mygo/compareoutput"
	"github.com/egoist/mygo/internal/gpu"
	"github.com/egoist/mygo/internal/scene"
)

type outputImage struct {
	id, version   uint64
	view, texture uintptr
}

type outputSample struct {
	texture uintptr
	row     *compareoutput.Row
}

type outputTrace struct {
	trace           *compareoutput.Trace
	candidate, last outputImage
	used            bool
	current         *compareoutput.Row
	source          int
	slots           [8]outputSample
	queued          *outputSample
}

func (r *Renderer) beginOutput() {
	o := &r.output
	o.candidate, o.used, o.current, o.queued = outputImage{}, false, nil, nil
	if o.trace != nil {
		r.pollOutput()
	}
}

func (r *Renderer) outputView(img *scene.Image, view uintptr) {
	tr := compareoutput.Active()
	if tr == nil || img.Surface == nil || r.drawing != r.rtv {
		return
	}
	if img.W != compareoutput.Width || img.H != compareoutput.Height || img.Surface.Native == 0 ||
		img.Surface.Format != scene.SurfaceBGRA || view == 0 {
		tr.Fail("unexpected-video-surface")
		return
	}
	t := r.video.shared[img.Surface.NativeID]
	if t == nil || t.srv != view || !r.video.holds(t.mutex) {
		tr.Fail("video-texture-not-acquired")
		return
	}
	candidate := outputImage{img.ID(), img.Version(), view, t.tex}
	if r.output.candidate.id != 0 && r.output.candidate != candidate {
		tr.Fail("multiple-video-images")
	}
	r.output.candidate = candidate
}

func (r *Renderer) outputDraw(batch *gpu.Batch, instances []gpu.Instance, scissor gpu.Scissor) {
	o := &r.output
	img := o.candidate
	if o.used || img.id == 0 || batch.Image != img.view {
		return
	}
	tr := compareoutput.Active()
	var rect [4]float32
	for _, in := range instances[batch.Start : batch.Start+batch.Count] {
		if in.Params[0] != 4 {
			continue
		}
		if in.Transform0 != [4]float32{1, 0, 0, 0} || in.Transform1[0] != 0 ||
			in.Transform1[1] != 1 || in.Transform1[2] != 0 || in.Transform2 != [4]float32{} ||
			in.UV != [4]float32{0, 0, 1, 1} || in.Params[3] <= 0 || rect != [4]float32{} {
			tr.Fail("unexpected-video-quad")
			return
		}
		x, y, w, h := in.Rect[0], in.Rect[1], in.Rect[2], in.Rect[3]
		if x < float32(scissor.Right) && x+w > float32(scissor.Left) &&
			y < float32(scissor.Bottom) && y+h > float32(scissor.Top) {
			rect = in.Rect
		}
	}
	if rect == [4]float32{} {
		return
	}
	o.used = true
	if tr.VideoRect == [4]float32{} {
		tr.VideoRect = rect
	} else if tr.VideoRect != rect {
		tr.Fail("video-quad-changed")
	}
	if o.trace == nil {
		if tr.Bound {
			tr.Fail("renderer-changed")
			return
		}
		tr.Bound = true
		o.trace = tr
	}
	if o.last == img {
		return // Same compositor image version: UI redraw or repeated draw.
	}
	start := compareoutput.Tick()
	defer tr.Charge(start)
	for i := range o.slots {
		p := &o.slots[i]
		if p.row != nil {
			continue
		}
		if p.texture == 0 {
			desc := texture2DDesc{Width: compareoutput.MarkerWidth, Height: 2, MipLevels: 1, ArraySize: 1,
				Format: formatB8G8R8A8Unorm, SampleCount: 1, Usage: 3, CPUAccessFlags: 0x20000}
			if failed(call(r.device, devCreateTexture2D, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&p.texture)))) {
				tr.Fail("marker-staging-create-failed")
				return
			}
		}
		// Both strips are copied from the very texture sampled by this
		// draw, before releaseShared releases the decoder's keyed mutex.
		for row, y := range [...]uint32{972, 1039} {
			b := box{Left: 240, Top: y, Right: 1200, Bottom: y + 1, Back: 1}
			call(r.ctx, ctxCopySubresourceRegion, p.texture, 0, 0, uintptr(row), 0, img.texture, 0, uintptr(unsafe.Pointer(&b)))
		}
		o.queued = p
		return
	}
	tr.Fail("marker-staging-full")
}

func (r *Renderer) finishOutput(width, height int) {
	o := &r.output
	if o.trace == nil {
		return
	}
	size := [2]int{width, height}
	if o.trace.DrawSize == [2]int{} {
		o.trace.DrawSize = size
	} else if o.trace.DrawSize != size {
		o.trace.Fail("draw-extent-changed")
	}
	var ref int
	if o.used {
		ref = o.source
		if o.queued != nil {
			ref = -1
		} else if o.last != o.candidate || ref == 0 {
			o.trace.Fail("new-image-without-marker-copy")
		}
	} else if o.candidate.id != 0 && o.last != o.candidate {
		o.trace.Fail("new-image-without-video-draw")
	}
	o.current = o.trace.Append(ref)
	if o.current != nil && o.queued != nil {
		o.queued.row = o.current
		o.last, o.source = o.candidate, o.current.Seq
	}
}

func (r *Renderer) pollOutput() {
	o := &r.output
	for i := range o.slots {
		p := &o.slots[i]
		if p.row == nil {
			continue
		}
		start := compareoutput.Tick()
		var m mapped
		const read, doNotWait = 1, 0x100000
		hr := call(r.ctx, ctxMap, p.texture, 0, read, doNotWait, uintptr(unsafe.Pointer(&m)))
		switch {
		case uint32(hr) == dxgiErrorWasStillDrawing:
		case hr != 0:
			o.trace.Fail("marker-map-failed")
			p.row = nil
		default:
			if m.Data == 0 || m.RowPitch < compareoutput.MarkerWidth*4 || m.RowPitch > 1<<20 {
				o.trace.Fail("marker-map-invalid")
			} else {
				n := int(m.RowPitch)
				pixels := unsafe.Slice((*byte)(ptr(m.Data)), n*2)
				if id, ok := compareoutput.Decode(pixels[:n], pixels[n:]); ok {
					p.row.Marker = new(id)
					p.row.MarkerPTS = new(int64(id) * 1_000_000_000 / 60)
				} else {
					o.trace.Fail("marker-unreadable")
				}
			}
			call(r.ctx, ctxUnmap, p.texture, 0)
			p.row = nil
		}
		o.trace.Charge(start)
	}
}

func (r *Renderer) closeOutput() {
	o := &r.output
	if o.trace == nil {
		return
	}
	r.pollOutput()
	for i := range o.slots {
		p := &o.slots[i]
		if p.row != nil {
			o.trace.Fail("marker-readback-not-drained")
		}
		free(&p.texture)
	}
	o.trace.Closed = true
	o.trace = nil
}

func (r *Renderer) untrackedPresent() {
	if t := compareoutput.Active(); t != nil {
		t.Fail("present-aside-unsupported")
	}
}

func (r *Renderer) outputPresent(sync, flags uintptr, params *presentParameters) uintptr {
	o := &r.output
	row := o.current
	if row == nil {
		return presentCall(r.swapChain, sync, flags, params)
	}
	enter := compareoutput.Tick()
	code := presentCall(r.swapChain, sync, flags, params)
	end := compareoutput.Tick()
	row.Attempts++
	row.Enter, row.Return, row.HRESULT = enter, end, uint32(code)
	return code
}
