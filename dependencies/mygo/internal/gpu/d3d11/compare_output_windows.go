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
	generation    int
}

type outputSample struct {
	texture uintptr
	row     *compareoutput.Row
}

type outputTrace struct {
	trace           *compareoutput.Trace
	candidate, last outputImage
	textures        map[uint64]bool
	viewport        [2]int
	scale           float32
	used            bool
	instance        int
	quad            compareoutput.Quad
	projection      compareoutput.Projection
	covered         uint8
	scissors        [2]compareoutput.Bounds
	firstScissor    compareoutput.Bounds
	current         *compareoutput.Row
	source          int
	slots           [8]outputSample
}

func (r *Renderer) beginOutput(width, height int, scale float32) {
	o := &r.output
	o.candidate, o.used, o.current, o.covered = outputImage{}, false, nil, 0
	o.viewport, o.scale = [2]int{width, height}, scale
	o.scissors = [2]compareoutput.Bounds{}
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
	o := &r.output
	if !o.textures[img.Surface.NativeID] {
		const textureGetDesc = 10 // ID3D11Texture2D::GetDesc
		var desc texture2DDesc
		call(t.tex, textureGetDesc, uintptr(unsafe.Pointer(&desc)))
		tr.Surface = [2]uint32{desc.Width, desc.Height}
		tr.SurfaceFormat = desc.Format
		if desc.Width != compareoutput.Width || desc.Height != compareoutput.Height ||
			desc.Format != formatB8G8R8A8Unorm || desc.SampleCount != 1 ||
			desc.MipLevels != 1 || desc.ArraySize != 1 {
			tr.Fail("video-texture-layout-mismatch")
			return
		}
		if o.textures == nil {
			o.textures = make(map[uint64]bool)
		}
		o.textures[img.Surface.NativeID] = true
	}
	candidate := outputImage{id: img.ID(), version: img.Version(), view: view, texture: t.tex}
	if tr.MF != nil {
		candidate.generation = tr.MF.Reference(img.Surface.NativeID, img.ID(), img.Version(), compareoutput.Tick)
	}
	if r.output.candidate.id != 0 && r.output.candidate != candidate {
		tr.Fail("multiple-video-images")
	}
	r.output.candidate = candidate
}

func outputBounds(scissor gpu.Scissor) compareoutput.Bounds {
	return compareoutput.Bounds{float64(scissor.Left), float64(scissor.Top), float64(scissor.Right), float64(scissor.Bottom)}
}

func (r *Renderer) outputDraw(batch *gpu.Batch, instances []gpu.Instance, scissor gpu.Scissor) {
	o := &r.output
	img := o.candidate
	if img.id == 0 || batch.Image != img.view {
		return
	}
	tr := compareoutput.Active()
	start := compareoutput.Tick()
	defer tr.Charge(start)
	sc := outputBounds(scissor)
	for i := batch.Start; i < batch.Start+batch.Count; i++ {
		in := &instances[i]
		if in.Params[0] != 4 {
			continue
		}
		if !o.used || i != o.instance {
			q := compareoutput.Quad{Rect: in.Rect, UV: in.UV, Transform0: in.Transform0,
				Transform1: in.Transform1, Transform2: in.Transform2, Clip: in.Clip,
				Radii: in.Radii, ClipRadii: in.ClipRadii, Opacity: in.Params[3], ClipMask: batch.ClipMask != 0}
			projected, reason := compareoutput.Project(q, o.viewport)
			if reason == "" && !(o.scale > 0 && o.scale <= 100) {
				reason = "scene-scale-invalid"
			}
			if reason != "" {
				tr.ObserveGeometry(reason, q, projected, o.viewport, o.scale, sc, o.scissors, o.covered)
				return
			}
			rect := projected.Video
			video := compareoutput.Bounds{rect[0], rect[1], rect[0] + rect[2], rect[1] + rect[3]}
			if !video.Intersects(sc) {
				continue
			}
			if o.used {
				tr.ObserveGeometry("multiple-matching-video-instances", q, projected, o.viewport, o.scale, sc, o.scissors, o.covered)
				return
			}
			if o.trace == nil {
				if tr.Bound {
					tr.Fail("renderer-changed")
					return
				}
				tr.Bound, o.trace = true, tr
			}
			o.used, o.instance, o.quad, o.projection = true, i, q, projected
			o.firstScissor = sc
		}
		for row, marker := range o.projection.Markers {
			if marker.Inside(sc) {
				o.covered |= 1 << row
				o.scissors[row] = sc
			}
		}
	}
}

func (r *Renderer) queueOutput() *outputSample {
	o := &r.output
	tr := o.trace
	img := o.candidate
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
				return nil
			}
		}
		// Both strips are copied from the very texture sampled by this
		// draw, before releaseShared releases the decoder's keyed mutex.
		for row, y := range compareoutput.MarkerRows() {
			b := box{Left: compareoutput.MarkerLeft, Top: uint32(y), Right: compareoutput.MarkerLeft + compareoutput.MarkerWidth, Bottom: uint32(y + 1), Back: 1}
			call(r.ctx, ctxCopySubresourceRegion, p.texture, 0, 0, uintptr(row), 0, img.texture, 0, uintptr(unsafe.Pointer(&b)))
		}
		return p
	}
	tr.Fail("marker-staging-full")
	return nil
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
	var queued *outputSample
	if o.used {
		if o.trace.VideoRect == [4]float64{} {
			o.trace.VideoRect = o.projection.Video
			o.trace.MarkerRects = o.projection.Markers
			o.trace.SceneScale = o.scale
		} else if o.trace.VideoRect != o.projection.Video || o.trace.MarkerRects != o.projection.Markers || o.trace.SceneScale != o.scale {
			o.trace.ObserveGeometry("video-projection-changed", o.quad, o.projection, o.viewport, o.scale, o.firstScissor, o.scissors, o.covered)
		}
		ref = o.source
		if o.last != o.candidate {
			if o.covered != 3 {
				o.trace.ObserveGeometry("marker-outside-dirty-scissors", o.quad, o.projection, o.viewport, o.scale, o.firstScissor, o.scissors, o.covered)
			} else {
				o.trace.ObserveFirstGeometry(o.quad, o.projection, o.viewport, o.scale, o.scissors)
				queued = r.queueOutput()
			}
			if queued != nil {
				ref = -1
			}
		}
	} else if o.candidate.id != 0 && o.last != o.candidate {
		o.trace.Fail("new-image-without-video-draw")
	}
	o.current = o.trace.Append(ref)
	if o.current != nil && o.used {
		o.current.MFGeneration = o.candidate.generation
		if o.candidate.generation != 0 && o.last != o.candidate && queued == nil {
			o.current.MarkerRead = "copy-not-queued"
		}
	}
	if o.current != nil && queued != nil {
		queued.row = o.current
		if o.current.MFGeneration != 0 {
			o.current.MarkerRead = "queued"
		}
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
			recordMarkerRead(p.row, "map-failed")
			p.row = nil
		default:
			if m.Data == 0 || m.RowPitch < compareoutput.MarkerWidth*4 || m.RowPitch > 1<<20 {
				o.trace.Fail("marker-map-invalid")
				recordMarkerRead(p.row, "map-invalid")
			} else {
				n := int(m.RowPitch)
				pixels := unsafe.Slice((*byte)(ptr(m.Data)), n*2)
				if id, ok := compareoutput.Decode(pixels[:n], pixels[n:]); ok && id < 30*o.trace.FPS {
					p.row.Marker = new(id)
					p.row.MarkerPTS = new(int64(id) * 1_000_000_000 / int64(o.trace.FPS))
					recordMarkerRead(p.row, "decoded")
				} else {
					o.trace.Fail("marker-unreadable")
					recordMarkerRead(p.row, "unreadable")
				}
			}
			call(r.ctx, ctxUnmap, p.texture, 0)
			p.row = nil
		}
		o.trace.Charge(start)
	}
}

func recordMarkerRead(row *compareoutput.Row, outcome string) {
	if row.MFGeneration != 0 {
		row.MarkerRead, row.MarkerReadAt = outcome, compareoutput.Tick()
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
			recordMarkerRead(p.row, "not-drained")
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
