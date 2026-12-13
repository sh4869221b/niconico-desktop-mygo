package ui

import "github.com/egoist/mygo/internal/text"

// MeasureTextExtent returns the size in DIPs without building the editing
// offsets of ShapeText. With centered lines it returns the furthest right
// and bottom edges, using the same alignment as MeasureSystemTextApart.
func MeasureTextExtent(content string, font Font, width float32, centered bool) (float32, float32) {
	return measureTextExtent(text.Shared(), content, font, width, centered)
}

func measureTextExtent(s *text.System, content string, font Font, width float32, centered bool) (float32, float32) {
	return layoutExtent(s.Shape(extentParams(content, font, width, centered)), centered)
}

func extentParams(content string, font Font, width float32, centered bool) text.Params {
	params := text.Params{Text: content, Style: font.style(), Width: width, KeepSpaces: true}
	if centered {
		params.Align = text.Center
		params.Spans = encodeSpans([]Span{{Text: content}})
	}
	return params
}

func layoutExtent(layout *text.Layout, centered bool) (float32, float32) {
	if !centered {
		return layout.Width, layout.Height
	}
	var w, h float32
	for _, line := range layout.Lines {
		w = max(w, line.X+line.Width)
		h = max(h, line.Y+line.Height)
	}
	return w, h
}
