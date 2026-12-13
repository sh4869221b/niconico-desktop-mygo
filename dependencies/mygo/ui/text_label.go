package ui

import (
	"unicode"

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

// Extent is MeasureTextExtent for the current view. It keeps unwrapped
// layouts in the same cache the painter uses, including during lookahead.
func (labels TextLabels) Extent(content string, font Font, width float32, centered bool) (float32, float32) {
	s := labels.system
	if s == nil {
		s = text.Shared()
	}
	if width != 0 || centered {
		return measureTextExtent(s, content, font, width, centered)
	}
	l := s.Layout(text.Params{Text: content, Style: font.style(), KeepSpaces: true})
	return l.Width, l.Height
}

// Draw paints a non-wrapping label with the same alignment, stroke and
// glyph placement as a Text element. The caller clips the group of labels.
func (labels TextLabels) Draw(p *Painter, r Rect, content string, font Font, fill Color, stroke TextStroke, centered bool) {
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
	p.textForeground(l, r.X, r.Y, fill, textStyle{size: font.Size, strokeWidth: stroke.width, strokeColor: stroke.color}, nil)
	p.opaque = saved
}
