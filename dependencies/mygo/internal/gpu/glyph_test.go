package gpu

import (
	"reflect"
	"slices"
	"testing"

	"github.com/egoist/mygo/internal/scene"
)

// Splitting a run into single-glyph operations forces the ordinary add
// path for every glyph without changing the painter's order.
func TestGlyphRunInstances(t *testing.T) {
	s := scene.Scene{Width: 320, Height: 200, MaskAtlas: scene.NewAtlas(1, 128, 128), ColorAtlas: scene.NewAtlas(4, 256, 256)}
	for i := range 23 {
		s.Glyphs = append(s.Glyphs, scene.Glyph{
			X: float32(i) * 11.7, Y: 16.5, UW: uint16(6 + i%5), VH: 14, U: uint16(i * 3), V: uint16(i + 1),
			Color: scene.Color{R: uint8(9 * i), B: 98, A: uint8(10 * i)}, Thin: i%2 != 0,
			Colored: i >= 3 && i <= 5, Subpixel: i >= 11 && i <= 14,
		})
	}
	s.Wide = []scene.WideColors{{Set: scene.WideColor, Color: [4]float32{1.1, 0, 0.5, 0.75}}}
	s.Glyphs[1].Wide, s.Glyphs[9].Wide = 1, 1
	s.Glyphs[7].UW, s.Glyphs[19].VH = 0, 0
	s.Glyphs[15].Transform = scene.Scaling(1.3, 1.2)
	s.Glyphs[20].Transform = scene.Scaling(0, 1)
	image := func(*scene.Image) uintptr { return 1 }
	for _, paint := range []scene.Paint{scene.PaintSolid, scene.PaintLinear} {
		run := scene.Op{Kind: scene.OpGlyphs, End: int32(len(s.Glyphs)), Paint: paint,
			Color: scene.Color{R: 101, A: 255}, Color2: scene.Color{G: 101, A: 192},
			Gradient: [4]float32{0, 1, 160, 110}, Opacity: 0.9}
		for _, classes := range []bool{false, true} {
			for _, width := range []float32{0, 119.5, 300} {
				clip := scene.Op{Kind: scene.OpPushClip, Rect: scene.Rect{W: width, H: 120}, Radii: [4]float32{12, 3, 5, 1}}
				s.Ops = []scene.Op{clip, run, {Kind: scene.OpPopClip}}
				got, want := Builder{Classes: classes, Wide: true}, Builder{Classes: classes, Wide: true}
				got.Build(&s, image)
				s.Ops = []scene.Op{clip}
				for i := range s.Glyphs {
					one := run
					one.Start, one.End = int32(i), int32(i+1)
					s.Ops = append(s.Ops, one)
				}
				s.Ops = append(s.Ops, scene.Op{Kind: scene.OpPopClip})
				want.Build(&s, image)
				if !slices.Equal(got.Instances, want.Instances) || !reflect.DeepEqual(got.Batches, want.Batches) {
					t.Fatalf("instances or batches changed for paint=%v classes=%v clip=%v", paint, classes, width)
				}
			}
		}
	}
}

func TestGlyphRunOcclusion(t *testing.T) {
	s := scene.Scene{Width: 320, Height: 180, MaskAtlas: scene.NewAtlas(1, 64, 64),
		Glyphs: []scene.Glyph{{X: 20, Y: 10, UW: 12, VH: 15}, {X: 40, Y: 10, UW: 10, VH: 15}},
		Ops: []scene.Op{
			{Kind: scene.OpPushClip, Rect: scene.Rect{W: 200, H: 180}},
			{Kind: scene.OpGlyphs, End: 2}, {Kind: scene.OpPopClip},
			{Kind: scene.OpFill, Color: scene.Color{A: 255}, Rect: scene.Rect{W: 100, H: 100}},
		}}
	var b Builder
	for _, x := range []float32{200, 0, 40, 199, 0} {
		s.Ops[3].Rect.X = x
		b.Build(&s, nil)
		if b.culled[1] != (x == 0) {
			t.Errorf("fill at %v: glyphs culled=%v", x, b.culled[1])
		}
	}
}

func TestGlyphRunHiddenByClipOrFill(t *testing.T) {
	s := scene.Scene{Width: 320, Height: 180, MaskAtlas: scene.NewAtlas(1, 64, 64), Glyphs: make([]scene.Glyph, 512)}
	for i := range s.Glyphs {
		s.Glyphs[i] = scene.Glyph{X: 10, Y: 10, UW: 12, VH: 14}
	}
	for _, width := range []float32{0, 200} {
		s.Ops = []scene.Op{{Kind: scene.OpPushClip, Rect: scene.Rect{W: width, H: 120}},
			{Kind: scene.OpGlyphs, End: int32(len(s.Glyphs))}, {Kind: scene.OpPopClip},
			{Kind: scene.OpFill, Color: scene.Color{A: 255}, Rect: scene.Rect{W: 100, H: 100}}}
		var b Builder
		b.Build(&s, nil)
		if len(b.Instances) != 1 || cap(b.Instances) >= len(s.Glyphs) {
			t.Fatalf("reserved a buffer for hidden glyphs at width %g", width)
		}
	}
}

// The player places a comment list beside a clipped video. Each of the
// 384 labels paints ten outlined glyphs, in stroke then fill order.
func BenchmarkClippedGlyphRuns(b *testing.B)  { benchmarkClippedGlyphs(b, false) }
func BenchmarkClippedGlyphStart(b *testing.B) { benchmarkClippedGlyphs(b, true) }

func benchmarkClippedGlyphs(b *testing.B, cold bool) {
	s := scene.Scene{Width: 1280, Height: 720, MaskAtlas: scene.NewAtlas(1, 512, 512),
		Ops: []scene.Op{{Kind: scene.OpPushClip, Rect: scene.Rect{W: 960, H: 540}}}}
	for i := range 384 {
		for pass := range 2 {
			start := int32(len(s.Glyphs))
			c := uint8(255 * pass)
			for j := range 10 {
				s.Glyphs = append(s.Glyphs, scene.Glyph{X: float32(i*13%690 + j*24), Y: float32(i * 23 % 500),
					U: uint16(j * 32), V: uint16(pass * 32), UW: 25, VH: 28, Color: scene.Color{R: c, G: c, B: c, A: 255}})
			}
			s.Ops = append(s.Ops, scene.Op{Kind: scene.OpGlyphs, Start: start, End: start + 10})
		}
	}
	s.Ops = append(s.Ops, scene.Op{Kind: scene.OpPopClip},
		scene.Op{Kind: scene.OpFill, Rect: scene.Rect{X: 960, W: 320, H: 720}, Color: scene.Color{A: 255}})
	builder := Builder{Classes: true}
	if !cold {
		builder.Build(&s, nil)
	}
	b.ReportAllocs()
	for b.Loop() {
		if cold {
			builder = Builder{Classes: true}
		}
		builder.Build(&s, nil)
	}
	if len(builder.Instances) != len(s.Glyphs)+1 || len(builder.Batches) != 2 {
		b.Fatalf("unexpected rendering workload: %d instances, %d batches", len(builder.Instances), len(builder.Batches))
	}
	b.ReportMetric(float64(len(builder.Instances)*InstanceSize), "instance-B")
	b.ReportMetric(float64(cap(builder.Instances)*InstanceSize), "reserved-B")
	b.ReportMetric(float64(len(builder.Batches)), "batches")
}
