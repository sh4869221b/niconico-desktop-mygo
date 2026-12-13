package text

import "github.com/egoist/mygo/internal/scene"

// LabelGlyph is a pair of cached glyph images and their device origin.
type LabelGlyph struct {
	Index         int
	Fill, Stroke  GlyphImage
	Pen, Baseline float32
}

// CachedLabel looks up both passes of an untransformed line together.
// It returns the visible glyphs in dst and whether to join overlapping
// fills. A nil slice asks the ordinary painter to handle the whole line:
// misses still allocate and retry in exactly the usual stroke/fill order.
func (s *System) CachedLabel(dst []LabelGlyph, line *Line, box, clip scene.Rect, scale, width float32, shade Shade, opaque bool) ([]LabelGlyph, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	x, y := box.X, box.Y
	left, right := clip.X, clip.X+clip.W
	glyphs := line.Glyphs
	out := dst[:0]
	subpixel := opaque && s.subpixel
	stroke := strokeKey(width * scale)
	eng := s.engine()
	base := eng.baseline((y + line.Baseline) * scale)
	for i := range glyphs {
		g := &glyphs[i]
		pen := (x + g.X) * scale
		if g.Object || pen > (right+width)*scale || pen+(g.Advance+g.Size+width)*scale < left*scale {
			continue
		}
		if g.Font == nil || len(out) == len(dst) {
			return nil, false
		}
		q, _, carry := s.place(g.Font, scale, subpixel, pen)
		key := glyphKey{font: g.Font, id: g.ID, scale: uint32(scale*256 + 0.5), subX: uint8(q),
			shade: g.Font.shadeFor(shade), subpixel: subpixel, stroke: stroke}
		edge := s.lookupGlyph(key)
		if edge == nil {
			return nil, false
		}
		d := &dst[len(out)]
		out = dst[:len(out)+1]
		d.Index = i
		d.Pen = pen
		d.Baseline = base
		if g.Y != line.Baseline {
			d.Baseline = eng.baseline((y + g.Y) * scale)
		}
		edge.used = s.frame
		d.Stroke = edge.GlyphImage
		d.Stroke.Left += carry
		// At the edge of the clip the stroke may be the only visible pass.
		if pen > right*scale || pen+(g.Advance+g.Size)*scale < left*scale {
			d.Fill = GlyphImage{}
			continue
		}
		key.stroke = 0
		e := s.lookupGlyph(key)
		if e == nil {
			return nil, false
		}
		e.used = s.frame
		d.Fill = e.GlyphImage
		d.Fill.Left += carry
	}
	return out, eng.join()
}
