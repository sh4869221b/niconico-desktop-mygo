package ui

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/internal/scene"
)

func TestLabelPainterKeepsOrderAcrossClipsAndOtherPaints(t *testing.T) {
	rec := NewRecorder(func(c *Context) {
		labels := c.TextLabels()
		Box(c).Fill().Draw(func(p *Painter, r Rect) {
			group := labels.Painter(p)
			draw := func(x float32) {
				group.Draw(Rect{X: x, W: 30, H: 40}, "A", Font{Family: "Arial", Size: 18},
					RGB(255, 0, 0), NewTextStroke(2, RGB(0, 0, 0)), false)
			}
			draw(1)
			draw(21)
			p.Fill(Rect{X: 10, W: 20, H: 20}, RGB(0, 255, 0), 0)
			draw(41)
			p.Clip(Rect{X: 60, W: 50, H: r.H}, 0, func() {
				draw(61)
				draw(81)
			})
			draw(101)
			group = labels.Painter(p)
			draw(121)
		})
	}, RecorderOptions{Width: 160, Height: 48})
	defer rec.Close()
	rec.Frame(0) // the first lookup may miss and use ordinary text painting
	s := rec.Frame(time.Second / 60)
	if len(s.Glyphs) == 0 {
		t.Skip("no system font")
	}
	var counts []int32
	var next int32
	for _, op := range s.Ops {
		if op.Kind != scene.OpGlyphs {
			continue
		}
		if op.Start != next {
			t.Fatalf("nonconsecutive glyphs at %d, want %d", op.Start, next)
		}
		counts = append(counts, op.End-op.Start)
		next = op.End
	}
	if !slices.Equal(counts, []int32{4, 2, 4, 2, 2}) || int(next) != len(s.Glyphs) {
		t.Fatalf("stroke and fill groups %v for %d glyphs", counts, len(s.Glyphs))
	}
	for i, g := range s.Glyphs {
		if g.Color.R != uint8(i%2)*255 {
			t.Fatal("stroke and fill order changed")
		}
	}
}
