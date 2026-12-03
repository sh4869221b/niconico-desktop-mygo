//go:build mygo_compare_native_ui || (windows && amd64 && mygo_mfgpudiag)

package ui

import (
	"math"
	"slices"

	"github.com/egoist/mygo/internal/scene"
)

// ComparisonPaintGeometry contains only rectangles in framebuffer pixels.
// A zero Picture indicates that the video draw could not be verified.
type ComparisonPaintGeometry struct {
	Framebuffer [2]int
	Scale       float32
	WindowScale float32
	Box         Rect
	Picture     Rect
}

// ObserveComparisonPaint attaches a one-shot observer to this build's node.
// It runs where DrawOver does, without changing the scene or inspecting pixels.
// For a Video element, it verifies the actual image operation before any
// application DrawOver callback can append other operations.
func (e Element) ObserveComparisonPaint(video *VideoPlayer, receive func(ComparisonPaintGeometry)) {
	n := e.node()
	if n == nil || receive == nil {
		return
	}
	previous := n.paintAfterFn
	n.paintAfterFn = func(p *Painter, box Rect) {
		receive(p.comparisonGeometry(n, box, video))
		if previous != nil {
			previous(p, box)
		}
	}
}

func (p *Painter) comparisonGeometry(n *node, box Rect, video *VideoPlayer) (out ComparisonPaintGeometry) {
	if p.s != &p.rt.scene || !p.rt.inFrame || p.owner != n.st || p.scale <= 0 || p.s.Zoom <= 0 {
		return out
	}
	out.Framebuffer = [2]int{p.s.Width, p.s.Height}
	out.Scale, out.WindowScale = p.scale, p.scale/p.s.Zoom
	ops := p.s.Ops
	frame := scene.Rect{W: float32(p.s.Width), H: float32(p.s.Height)}
	m := p.transform.Pixels(p.scale)
	if !comparisonAxisAligned(m) {
		return out
	}
	viewport := m.Bounds(p.snap(box))
	if n.flags&(flagClipX|flagClipY|flagScrollX|flagScrollY) != 0 {
		// DrawOver is called after the element's own clip has been popped.
		// Reuse the clip the painter uses for this element's children.
		inner, radii := n.clipRect()
		viewport = comparisonClip(viewport, scene.Op{Rect: p.snap(inner), Radii: p.radii(radii), Transform: m})
	}
	out.Box = Rect(comparisonClipped(viewport, frame, ops))
	if video == nil || video.bitmap == nil || n.image != video.bitmap || n.first != nil || len(ops) == 0 {
		return out
	}
	op := ops[len(ops)-1]
	if op.Kind != scene.OpImage || op.Image == nil ||
		(op.Image != video.bitmap.img && !slices.Contains(video.bitmap.levels, op.Image)) ||
		!comparisonAxisAligned(op.Transform) || op.Radii != [4]float32{} {
		return out
	}
	out.Picture = Rect(comparisonClipped(op.Transform.Bounds(op.Rect), frame, ops[:len(ops)-1]))
	return out
}

func comparisonAxisAligned(m scene.Affine) bool {
	return !m.Set || !m.Behind && m.A > 0 && m.D > 0 && m.B == 0 && m.C == 0 && m.G == 0 && m.H == 0
}

func comparisonClipped(rect, frame scene.Rect, ops []scene.Op) scene.Rect {
	// A previously closed sibling clip cannot affect this draw. Walk the
	// scene's current stack backwards without retaining operations or images.
	rect = rect.Intersect(frame)
	nested := 0
	for i := len(ops) - 1; i >= 0 && !rect.Empty(); i-- {
		switch ops[i].Kind {
		case scene.OpPopClip:
			nested++
		case scene.OpPushClip:
			if nested != 0 {
				nested--
			} else {
				rect = comparisonClip(rect, ops[i])
			}
		}
	}
	if rect.Empty() || nested != 0 {
		return scene.Rect{}
	}
	for _, v := range [...]float32{rect.X, rect.Y, rect.W, rect.H} {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return scene.Rect{}
		}
	}
	return rect
}

func comparisonClip(rect scene.Rect, clip scene.Op) scene.Rect {
	if clip.Image != nil || clip.Paint != scene.PaintSolid || !comparisonAxisAligned(clip.Transform) {
		return scene.Rect{}
	}
	box := clip.Transform.Bounds(clip.Rect)
	rect = rect.Intersect(box)
	if clip.Radii == [4]float32{} || rect.Empty() {
		return rect
	}
	// Admit a rounded ancestor only when its corners cannot touch this
	// rectangle. Include the antialiasing edge, even for continuous corners.
	for i, radius := range scene.FitRadii(clip.Rect, clip.Radii) {
		if radius <= 0 {
			continue
		}
		reach := 2*radius + 1
		corner := scene.Rect{X: clip.Rect.X, Y: clip.Rect.Y, W: reach, H: reach}
		if i == 1 || i == 2 {
			corner.X += clip.Rect.W - reach
		}
		if i == 2 || i == 3 {
			corner.Y += clip.Rect.H - reach
		}
		if !rect.Intersect(clip.Transform.Bounds(corner)).Empty() {
			return scene.Rect{}
		}
	}
	return rect
}
