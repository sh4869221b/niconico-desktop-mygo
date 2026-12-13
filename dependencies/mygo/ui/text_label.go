package ui

import (
	"math"
	"slices"
	"unicode"

	"github.com/egoist/mygo/internal/scene"
	"github.com/egoist/mygo/internal/text"
)

// TextLabels shares a view's bounded layout cache between measuring and
// painting positioned labels. Use it on the window's UI thread only.
type TextLabels struct {
	system *text.System
	dir    Direction
	gen    uint64
}

func (c *Context) TextLabels() TextLabels {
	if c.build() == nil {
		return TextLabels{}
	}
	c.rt.text.EnableGlyphHints()
	return TextLabels{system: c.rt.text, dir: c.Direction(), gen: c.rt.gen}
}

// Extent is MeasureTextExtent for the current view. Its bounded cache
// shares unwrapped layouts with the painter and reuses centered multiline
// measurements after seeks and changes in font size.
func (labels TextLabels) Extent(content string, font Font, width float32, centered bool) (float32, float32) {
	held := labels.NewLayout()
	return held.Extent(content, font, width, centered)
}

// LabelLayout keeps the last layout of one visible label. Like a Text
// element's held layout it survives eviction from the shared layout cache.
// Drop it with the label. Its zero value can be used for painting.
type LabelLayout struct {
	system *text.System
	gen    uint64
	layout *text.Layout
}

// NewLayout returns a label slot for measurement in this view.
func (labels TextLabels) NewLayout() LabelLayout {
	return LabelLayout{system: labels.system, gen: labels.gen}
}

// Extent measures as TextLabels.Extent does. Keep the unwrapped layout
// for Draw even if a later measurement centers the lines at another width.
func (h *LabelLayout) Extent(content string, font Font, width float32, centered bool) (float32, float32) {
	s := h.system
	if s == nil {
		return MeasureTextExtent(content, font, width, centered)
	}
	layout := s.Layout(extentParams(content, font, width, centered))
	if !centered {
		h.layout = layout
	}
	return layoutExtent(layout, centered)
}

// LabelPainter collects consecutive labels in the same clip during one
// paint callback. Each glyph has its own color, so the stroke and fill
// of one label can precede those of the next in a single scene operation.
type LabelPainter struct {
	p       *Painter
	dir     Direction
	last    int
	scratch [64]text.LabelGlyph // reused within this callback only
}

// Painter starts a group at the current clip. Use it only in this callback.
func (labels TextLabels) Painter(p *Painter) LabelPainter {
	return LabelPainter{p: p, dir: labels.dir}
}

// ReserveGlyphs leaves room for a batch of labels. The estimate counts
// the outline and fill separately. Additional glyphs grow as usual.
func (labels *LabelPainter) ReserveGlyphs(n int) {
	if n > 0 {
		labels.p.s.Glyphs = slices.Grow(labels.p.s.Glyphs, n)
	}
}

// Draw paints a non-wrapping label with the same alignment, stroke and
// glyph placement as a Text element. The caller clips the group of labels.
// When held is non-nil we can reuse this label's last layout from this
// view and font generation if all its layout parameters still match.
func (labels *LabelPainter) Draw(held *LabelLayout, r Rect, content string, font Font, fill Color, stroke TextStroke, centered bool) {
	p := labels.p
	params := text.Params{Text: content, Style: font.style(), KeepSpaces: true}
	var prior, l *text.Layout
	if held != nil && held.system == p.rt.text && held.gen == p.rt.gen && !p.rt.noLayoutCache {
		prior = held.layout
	}
	get := func() *text.Layout {
		if prior != nil && sameParams(&prior.Params, &params) {
			return prior
		}
		return p.rt.text.Layout(params)
	}

	// A line with trailing spaces or RTL text required a width-aware
	// layout last time. Check that exact layout before asking the shared
	// cache for the unwrapped measurement, which might be long gone.
	left := !centered && labels.dir != RightToLeft
	if left && prior != nil && prior.Params.NoWrap {
		want := text.Params{Text: content, Style: params.Style, NoWrap: true, Width: max(r.W, 1)}
		if sameParams(&prior.Params, &want) {
			l = prior
		}
	}
	if l == nil && left {
		// The extra width of a left-aligned box does not move its glyphs.
		// A right-to-left paragraph or hanging spaces need the ordinary
		// element layout: Text trims line ends, Extent measures them.
		l = get()
		for _, line := range l.Lines {
			if line.RTL || line.End > line.Start && unicode.IsSpace(l.Runes[line.End-1]) {
				l = nil
				break
			}
		}
	}
	if l == nil {
		params.Width, params.NoWrap, params.KeepSpaces = max(r.W, 1), true, false
		params.RTL = labels.dir == RightToLeft
		if centered {
			params.Align = text.Center
			if !params.RTL && (prior == nil || prior.Params.KeepSpaces) {
				l = p.rt.text.CenterLabel(prior, content, params.Style, params.Width)
			}
		} else if params.RTL {
			params.Align = text.Right
		}
		if l == nil {
			l = get()
		}
	}
	if held != nil && !p.rt.noLayoutCache {
		*held = LabelLayout{system: p.rt.text, gen: p.rt.gen, layout: l}
	}
	saved := p.opaque
	if !p.transform.Set {
		p.opaque = p.covered(intersect(r, p.clip))
	}
	if !labels.paintCachedLabel(l, r, fill, stroke) {
		labels.last = 0
		p.textForeground(l, r.X, r.Y, fill, textStyle{size: font.Size, strokeWidth: stroke.width, strokeColor: stroke.color}, nil)
	}
	p.opaque = saved
}

// paintCachedLabel looks up both images under one lock per line. Collect
// the whole label before drawing so all strokes precede all fills, even on
// a cache miss or when we run out of scratch and use textForeground.
// Leave wide colors to the usual painter to record their scene indices.
func (labels *LabelPainter) paintCachedLabel(l *text.Layout, r Rect, fill Color, stroke TextStroke) bool {
	p := labels.p
	const capacity = len(labels.scratch)
	if l == nil || len(l.Lines) > capacity || stroke.width <= 0 || stroke.color.A == 0 ||
		fill.wide.ok() || stroke.color.wide.ok() || p.transform.Set ||
		p.inline != nil && (p.inline.first != nil || p.inline.world.Set) {
		return false
	}
	shade := text.ShadeOf(fill.R, fill.G, fill.B)
	scratch := &labels.scratch
	var ends [capacity]uint8
	var join bool
	glyphs := scratch[:0]
	for i := range l.Lines {
		line := &l.Lines[i]
		if r.Y+line.Y <= p.clip.Y+p.clip.H && r.Y+line.Y+line.Height >= p.clip.Y {
			visible, joined := p.rt.text.CachedLabel(scratch[len(glyphs):], line, scene.Rect(r), scene.Rect(p.clip), p.scale, stroke.width, shade, p.opaque)
			if visible == nil {
				return false
			}
			glyphs = scratch[:len(glyphs)+len(visible)]
			join = joined
		}
		ends[i] = uint8(len(glyphs))
	}
	begin := int32(len(p.s.Glyphs))
	border := stroke.color.Alpha(p.opacity).scene()
	color := fill.Alpha(p.opacity).scene()
	// Write to the existing scene storage. Some glyphs have only an
	// outline at the clip edge, or neither pass for a space.
	dst := slices.Grow(p.s.Glyphs, 2*len(glyphs))
	n := len(dst)
	dst = dst[:n+2*len(glyphs)]
	for i := range glyphs {
		g := &glyphs[i]
		if g.Stroke.OK {
			setLabelGlyph(&dst[n], g, &g.Stroke, border)
			n++
		}
	}
	if !join {
		for i := range glyphs {
			g := &glyphs[i]
			if g.Fill.OK {
				setLabelGlyph(&dst[n], g, &g.Fill, color)
				n++
			}
		}
	}
	p.s.Glyphs = dst[:n]
	if join {
		run := &p.rt.glyphRun
		run.ids, run.pens, run.glyphs = run.ids[:0], run.pens[:0], run.glyphs[:0]
		run.scale = p.scale
		// Overlapping fills can join only within a line. The glyph indices
		// used by the joiner are also relative to that line.
		first := 0
		for i := range l.Lines {
			line := &l.Lines[i]
			for j := first; j < int(ends[i]); j++ {
				g := &glyphs[j]
				if !g.Fill.OK {
					continue
				}
				var sg scene.Glyph
				setLabelGlyph(&sg, g, &g.Fill, color)
				run.add(p, line.Glyphs[g.Index], g.Fill, g.Pen, sg, shade, g.Baseline)
			}
			run.flush(p)
			first = int(ends[i])
		}
	}
	if end := int32(len(p.s.Glyphs)); end > begin {
		// Only extend our own last op, never across a new clip or
		// another paint command.
		if n := len(p.s.Ops); n > 0 && labels.last == n && p.s.Ops[n-1].End == begin {
			p.s.Ops[n-1].End = end
		} else {
			p.add(scene.Op{Kind: scene.OpGlyphs, Start: begin, End: end})
			labels.last = len(p.s.Ops)
		}
	}
	return true
}

// Write every field, including the unused transform and wide color.
// A different paint operation may have occupied this slot last frame.
func setLabelGlyph(dst *scene.Glyph, g *text.LabelGlyph, gi *text.GlyphImage, c scene.Color) {
	dst.Transform = scene.Affine{}
	dst.Wide = 0
	dst.X = float32(math.Floor(float64(g.Pen))) + gi.Left
	dst.Y = g.Baseline + gi.Top
	dst.W = float32(gi.W)
	dst.H = float32(gi.H)
	dst.U, dst.V, dst.UW, dst.VH = gi.X, gi.Y, gi.W, gi.H
	dst.Color, dst.Colored, dst.Subpixel, dst.Thin = c, gi.Colored, gi.Subpixel, gi.Thin
}
