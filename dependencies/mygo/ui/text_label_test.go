package ui

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/internal/scene"
	"github.com/egoist/mygo/style"
)

func TestLabelLayoutSurvivesEvictionAndChecksParams(t *testing.T) {
	for _, input := range []string{"moving", "padded　 ", "שלום"} {
		t.Run(input, func(t *testing.T) {
			var held LabelLayout
			content := input
			width := float32(160)
			dir := LeftToRight
			font := Font{Family: "Arial", Size: 18}
			var layer Element
			rec := NewRecorder(func() {
				layer = Box().Style(style.Width(style.Fill), style.Height(style.Fill)).Draw(func(p *Painter, r Rect) {
					labels := p.TextLabels()
					labels.dir = dir
					if held.system == nil {
						held = labels.NewLayout()
						held.Extent(content, font, 0, false)
					}
					group := labels.Painter(p)
					r.W = width
					group.Draw(&held, r, content, font, style.RGB(255, 0, 0), NewTextStroke(2, style.RGB(0, 0, 0)), false)
				})
			}, RecorderOptions{Width: 160, Height: 48})
			defer rec.Close()
			rec.Frame(0, func() { layer.Repaint() })
			s, first := held.system, held.layout
			if first == nil {
				t.Fatal("missing label layout")
			}
			// Evict the measured text from the shared cache, as happens during
			// a burst of many different comments on a single frame.
			for i := range 4200 {
				s.Layout(extentParams(strconv.Itoa(i), font, 0, false))
			}
			made := s.LayoutsMade()
			rec.Frame(time.Second/60, func() { layer.Repaint() })
			if held.layout != first || s.LayoutsMade() != made {
				t.Fatal("reshaped an unchanged active label after eviction")
			}
			if first.Params.NoWrap {
				width = 119.25
				rec.Frame(2*time.Second/60, func() { layer.Repaint() })
				if held.layout == first || held.layout.Params.Width != width {
					t.Fatal("stale alignment after resizing")
				}
				dir = RightToLeft
				rec.Frame(3*time.Second/60, func() { layer.Repaint() })
				if !held.layout.Params.RTL {
					t.Fatal("did not apply view direction")
				}
				dir = LeftToRight
			}
			content = "new"
			rec.Frame(4*time.Second/60, func() { layer.Repaint() })
			if held.layout == first || held.layout.Params.Text != content || held.layout.Params.RTL {
				t.Fatal("reused a layout for different text")
			}
			before := held
			s.Forget()
			if s.Generation() != before.gen {
				rec.Frame(5*time.Second/60, func() { layer.Repaint() })
				if held.layout == before.layout || held.gen != s.Generation() {
					t.Fatal("reused glyphs from a forgotten font")
				}
			}
		})
	}
}

func TestLabelPainterKeepsOrderAcrossClipsAndOtherPaints(t *testing.T) {
	dirty := false
	var layer Element
	rec := NewRecorder(func() {
		layer = Box().Style(style.Width(style.Fill), style.Height(style.Fill)).Draw(func(p *Painter, r Rect) {
			labels := p.TextLabels()
			if dirty {
				// The spare capacity may hold any previous scene's data.
				p.s.Glyphs = slices.Grow(p.s.Glyphs, 16)
				spare := p.s.Glyphs[len(p.s.Glyphs):][:16]
				for i := range spare {
					spare[i] = scene.Glyph{
						Transform: scene.Affine{Set: true, X: 7, Behind: true},
						Wide:      33, Colored: true, Subpixel: true, Thin: true,
					}
				}
			}
			group := labels.Painter(p)
			draw := func(x float32) {
				group.Draw(nil, Rect{X: x, W: 30, H: 40}, "A", Font{Family: "Arial", Size: 18},
					style.RGB(255, 0, 0), NewTextStroke(2, style.RGB(0, 0, 0)), false)
			}
			draw(1)
			draw(21)
			p.Fill(Rect{X: 10, W: 20, H: 20}, style.RGB(0, 255, 0), 0)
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
	rec.Frame(0, func() { layer.Repaint() }) // the first lookup may miss and use ordinary text painting
	s := rec.Frame(time.Second/60, func() { layer.Repaint() })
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
	want := slices.Clone(s.Glyphs)
	dirty = true
	if got := rec.Frame(2*time.Second/60, func() { layer.Repaint() }); !slices.Equal(got.Glyphs, want) {
		t.Fatal("a previous scene affected label glyphs")
	}
}

func TestLabelPainterClipsColdAndCachedRuns(t *testing.T) {
	var layer Element
	content := strings.Repeat("ABC", 120)
	rec := NewRecorder(func() {
		layer = Box().Style(style.Width(style.Fill), style.Height(style.Fill)).Draw(func(p *Painter, r Rect) {
			p.ClipLabels(Rect{X: 200, W: 60, H: 48}, func() {
				group := p.TextLabels().Painter(p)
				group.Draw(nil, Rect{X: -200, W: 5000, H: 48}, content, Font{Family: "Arial", Size: 18},
					style.RGB(255, 0, 0), NewTextStroke(2, style.RGB(0, 0, 0)), false)
			})
		})
	}, RecorderOptions{Width: 960, Height: 48})
	defer rec.Close()
	for i := range 2 {
		frame := rec.Frame(time.Duration(i)*time.Second/60, layer.Repaint)
		if n := len(frame.Glyphs); n == 0 || n > 64 {
			t.Fatalf("frame %d retained %d glyphs in a 60 DIP clip", i, n)
		}
	}
}
