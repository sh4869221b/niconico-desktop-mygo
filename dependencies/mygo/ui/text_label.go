package ui

import (
	"math"
	"unicode"

	"github.com/egoist/mygo/internal/scene"
	"github.com/egoist/mygo/internal/text"
)

// TextLabels shares a view's bounded layout cache between measuring and
// painting positioned labels. Use it on the window's UI thread only.
type TextLabels struct {
	system *text.System
	dir    Direction
}

func (c *Context) TextLabels() TextLabels {
	if c.build() == nil {
		return TextLabels{}
	}
	c.rt.text.EnableGlyphHints()
	return TextLabels{system: c.rt.text, dir: c.Direction()}
}

// Extent is MeasureTextExtent for the current view. Its bounded cache
// shares unwrapped layouts with the painter and reuses centered multiline
// measurements after seeks and changes in font size.
func (labels TextLabels) Extent(content string, font Font, width float32, centered bool) (float32, float32) {
	s := labels.system
	if s == nil {
		return MeasureTextExtent(content, font, width, centered)
	}
	return layoutExtent(s.Layout(extentParams(content, font, width, centered)), centered)
}

// LabelPainter collects consecutive labels in the same clip during one
// paint callback. Each glyph has its own color, so the stroke and fill
// of one label can precede those of the next in a single scene operation.
type LabelPainter struct {
	p    *Painter
	dir  Direction
	last int
}

// Painter starts a group at the current clip. Use it only in this callback.
func (labels TextLabels) Painter(p *Painter) LabelPainter {
	return LabelPainter{p: p, dir: labels.dir}
}

// Draw paints a non-wrapping label with the same alignment, stroke and
// glyph placement as a Text element. The caller clips the group of labels.
func (labels *LabelPainter) Draw(r Rect, content string, font Font, fill Color, stroke TextStroke, centered bool) {
	p := labels.p
	params := text.Params{Text: content, Style: font.style(), KeepSpaces: true}
	var l *text.Layout
	if !centered && labels.dir != RightToLeft {
		// The extra width of a left-aligned box does not move its glyphs.
		// A right-to-left paragraph or hanging spaces need the ordinary
		// element layout: Text trims line ends, Extent measures them.
		l = p.rt.text.Layout(params)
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
		} else if params.RTL {
			params.Align = text.Right
		}
		l = p.rt.text.Layout(params)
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
	const capacity = 64
	if l == nil || len(l.Lines) > capacity || stroke.width <= 0 || stroke.color.A == 0 ||
		fill.wide.ok() || stroke.color.wide.ok() || p.transform.Set ||
		p.inline != nil && (p.inline.first != nil || p.inline.world.Set) {
		return false
	}
	shade := text.ShadeOf(fill.R, fill.G, fill.B)
	var scratch [capacity]text.LabelGlyph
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
	for i := range glyphs {
		g := &glyphs[i]
		if g.Stroke.OK {
			p.s.Glyphs = append(p.s.Glyphs, labelGlyph(g, &g.Stroke, border))
		}
	}
	color := fill.Alpha(p.opacity).scene()
	if !join {
		for i := range glyphs {
			g := &glyphs[i]
			if g.Fill.OK {
				p.s.Glyphs = append(p.s.Glyphs, labelGlyph(g, &g.Fill, color))
			}
		}
	} else {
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
				sg := labelGlyph(g, &g.Fill, color)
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

func labelGlyph(g *text.LabelGlyph, gi *text.GlyphImage, c scene.Color) scene.Glyph {
	return scene.Glyph{
		X: float32(math.Floor(float64(g.Pen))) + gi.Left, Y: g.Baseline + gi.Top, W: float32(gi.W), H: float32(gi.H),
		U: gi.X, V: gi.Y, UW: gi.W, VH: gi.H,
		Color: c, Colored: gi.Colored, Subpixel: gi.Subpixel, Thin: gi.Thin,
	}
}
