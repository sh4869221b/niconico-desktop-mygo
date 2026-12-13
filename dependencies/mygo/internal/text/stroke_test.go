package text

import (
	"bytes"
	"fmt"
	"math"
	"math/rand/v2"
	"testing"
)

func strokeBitmap(b bitmap, r float32) bitmap { return strokeInto(b, r, nil) }
func strokeInto(b bitmap, r float32, scratch []byte) bitmap {
	var k strokeKernel
	return k.outline(b, r, scratch)
}

// Compare coverage byte-for-byte with the direct definition, including
// rounding at fractional radii and the empty space around a glyph.
func TestStrokeBitmapCoverage(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 11))
	for _, mode := range []string{"gray", "color", "subpixel"} {
		for _, size := range []int{1, 7, 19} {
			b := bitmap{left: -2, top: -5, w: size, h: size + 2, color: mode == "color", subpixel: mode == "subpixel"}
			n := b.w * b.h
			if mode != "gray" {
				n *= 4
			}
			b.pix = make([]byte, n)
			for i := range b.pix {
				switch rng.IntN(4) {
				case 0:
					b.pix[i] = 255
				case 1:
					b.pix[i] = byte(rng.Uint32())
				}
			}
			for _, r := range []float32{1.0 / 32, 0.5, 31.0 / 32, 1, 1.03125, 1.5, 1.9375, 2, 2.5625, 3.84375, 5, 5.03125, 7.71875} {
				got := strokeBitmap(b, r)
				pad := int(math.Ceil(float64(r))) + 1
				if got.w != b.w+2*pad || got.h != b.h+2*pad || got.left != b.left-pad || got.top != b.top-pad || got.color || got.subpixel {
					t.Fatal("changed stroke bounds or format")
				}
				if !bytes.Equal(got.pix, referenceStroke(b, r, pad)) {
					t.Fatalf("%s %dx%d radius %g changed stroke", mode, b.w, b.h, r)
				}
			}
		}
	}
}

func TestStrokeBitmapAllCoverageLevels(t *testing.T) {
	b := bitmap{w: 16, h: 16, pix: make([]byte, 256)}
	for i := range b.pix {
		b.pix[i] = byte(i)
	}
	for i := 1; i <= 6*32; i++ {
		r := float32(i) / 32
		if !bytes.Equal(strokeBitmap(b, r).pix, referenceStroke(b, r, int(math.Ceil(float64(r)))+1)) {
			t.Fatalf("different coverage at radius %g", r)
		}
	}
}

func TestStrokeInnerSquareCorners(t *testing.T) {
	// A single point of ink or a hole in an otherwise solid rectangle
	// switches from the kernel to the inner square at these radii.
	for _, fill := range []byte{0, 255} {
		b := bitmap{w: 25, h: 25, pix: bytes.Repeat([]byte{fill}, 25*25)}
		b.pix[12*b.w+12] = fill ^ 1
		for i := 1; i <= 6; i++ {
			boundary := 1 + float32(math.Sqrt(float64(2*i*i)))
			for _, r := range []float32{math.Nextafter32(boundary, 0), boundary, math.Nextafter32(boundary, 12)} {
				if !bytes.Equal(strokeBitmap(b, r).pix, referenceStroke(b, r, strokePad(r))) {
					t.Fatalf("different corner coverage for %d at radius %g", fill, r)
				}
			}
		}
	}
}

func referenceStroke(b bitmap, r float32, pad int) []byte {
	w, h := b.w+2*pad, b.h+2*pad
	out := make([]byte, w*h)
	for y := range h {
		for x := range w {
			var ink, inverse float32
			for dy := -pad; dy <= pad; dy++ {
				for dx := -pad; dx <= pad; dx++ {
					d := float32(math.Sqrt(float64(dx*dx + dy*dy)))
					if d >= r+1 {
						continue
					}
					u, v := x+dx-pad, y+dy-pad
					var a byte
					if u >= 0 && u < b.w && v >= 0 && v < b.h {
						i := v*b.w + u
						switch {
						case b.color:
							a = b.pix[i*4+3]
						case b.subpixel:
							a = max(b.pix[i*4], b.pix[i*4+1], b.pix[i*4+2])
						default:
							a = b.pix[i]
						}
					}
					c := float32(a) / 255
					if c > 0 {
						ink = max(ink, min(r+c-d, 1))
					}
					if c < 1 {
						inverse = max(inverse, min(r+1-c-d, 1))
					}
				}
			}
			if a := ink + inverse - 1; a > 0 {
				out[y*w+x] = byte(a*255 + 0.5)
			}
		}
	}
	return out
}

func BenchmarkStrokeBitmap(b *testing.B) {
	for _, size := range []int{24, 48, 96} {
		mask := bitmap{w: size, h: size, pix: make([]byte, size*size)}
		for i := range mask.pix {
			x, y := i%size, i/size
			d := min(x%(size/3), y%(size/3))
			if d == 1 {
				mask.pix[i] = 119
			} else if d > 1 && d < 2+size/12 {
				mask.pix[i] = 255
			}
		}
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			r := float32(size)/24 + 0.25
			b.ReportAllocs()
			var k strokeKernel
			for b.Loop() {
				k.outline(mask, r, nil)
			}
		})
	}
}

// Measure the mask calculation apart from shaping, at common player heights.
func BenchmarkCommentStrokes(b *testing.B) {
	s := New()
	defer s.CloseEngine()
	for _, height := range []int{360, 540, 720, 1080, 1440, 2160} {
		style := Style{Family: "Arial", Size: float32(height) * 26 / 360, Weight: 700, Lang: "ja", LineHeight: 1.15}
		l := s.Layout(Params{Text: "弾幕テスト漢字あ日様野良猫！abc#0123456", Style: style})
		var images []bitmap
		for _, g := range l.Lines[0].Glyphs {
			bm := s.engine().glyph(g.Font, g.ID, 1, 0, 0, false)
			if bm.w > 0 && bm.h > 0 {
				bm.pix = bytes.Clone(bm.pix)
				images = append(images, bm)
			}
		}
		if len(images) == 0 {
			b.Skip("no system glyphs available")
		}
		radius := float32(strokeKey(2*float32(height)/280)) / 32
		b.Run(fmt.Sprint(height), func(b *testing.B) {
			i := 0
			var k strokeKernel
			for b.Loop() {
				k.outline(images[i%len(images)], radius, nil)
				i++
			}
		})
	}
}

// Measure drawing a glyph that missed both the atlas and the retry cache.
func BenchmarkCommentGlyphBitmap(b *testing.B) {
	s := New()
	defer s.CloseEngine()
	style := Style{Family: "Arial", Size: 52, Weight: 700, Lang: "ja", LineHeight: 1.15}
	l := s.Layout(Params{Text: "弾幕テスト漢字あ日様野良猫！abc#0123456", Style: style})
	glyphs := l.Lines[0].Glyphs
	if len(glyphs) == 0 {
		b.Skip("no system glyphs available")
	}
	for _, mode := range []string{"Mask", "Subpixel"} {
		b.Run(mode, func(b *testing.B) {
			eng := s.engine()
			subpixel := mode == "Subpixel"
			count, i := 0, 0
			for b.Loop() {
				g := glyphs[i%len(glyphs)]
				m := eng.glyph(g.Font, g.ID, 1, float32(i%6)/6, 0, subpixel)
				if m.subpixel {
					count++
				}
				i++
			}
			b.ReportMetric(float64(count)/float64(b.N), "subpixel/op")
		})
	}
}

func TestStrokeUniformAreasAndPadding(t *testing.T) {
	// Include the wider column buffer, gaps, a solid core and both
	// sides of the small output buffer limit.
	for _, w := range []int{40, 71, 257} {
		b := bitmap{w: w, h: 28, pix: make([]byte, w*28)}
		for y := range b.h {
			for x := range w {
				if x < 18 || x > w-8 || x == w/2 && y == 13 {
					b.pix[y*w+x] = 255
				}
			}
		}
		for _, radius := range []float32{0.125, 1.9375, 3.84375, 7.71875} {
			var small [64 * 64]byte
			got := strokeInto(b, radius, small[:])
			want := referenceStroke(b, radius, strokePad(radius))
			if !bytes.Equal(got.pix, want) {
				t.Fatalf("width %d radius %g changed coverage", w, radius)
			}
		}
	}
}

func TestStrokeWordBoundaries(t *testing.T) {
	// Put one-pixel marks, gaps and partial coverage on either side
	// of group boundaries and near the end of the last source row.
	rng := rand.New(rand.NewPCG(577, 43))
	var k strokeKernel
	for _, r := range []float32{1, 1.03125, 2.5625, 3.84375, 7.71875, 15, 15.03125} {
		pad := strokePad(r)
		step := 64 - 2*(pad-1)
		for _, width := range []int{1, step - 1, step, step + 1, step*2 + 7} {
			b := bitmap{w: width, h: 7, pix: make([]byte, width*7)}
			for i := range b.pix {
				if rng.IntN(9) == 0 {
					b.pix[i] = byte(rng.Uint32())
				} else if i%width >= width/2 {
					b.pix[i] = 255
				}
			}
			b.pix[len(b.pix)-1] = 1
			if !bytes.Equal(k.outline(b, r, nil).pix, referenceStroke(b, r, pad)) {
				t.Fatalf("different coverage at radius %g, width %d", r, width)
			}
		}
	}
	for _, height := range []int{236, 237} {
		b := bitmap{w: 7, h: height, pix: make([]byte, height*7)}
		b.pix[len(b.pix)-3] = 129
		if !bytes.Equal(k.outline(b, 4, nil).pix, referenceStroke(b, 4, 5)) {
			t.Fatalf("different coverage at height %d", height)
		}
	}
}

func TestStrokeKernelReuse(t *testing.T) {
	var k strokeKernel
	for _, radius := range []float32{0.5, 0.5, 1.03125, 3.84375, 8, 2.5625, 1.5, 2.5625, 0.5} {
		for _, width := range []int{7, 17, 17, 4, 11, 7} {
			b := bitmap{w: width, h: 9, pix: make([]byte, width*9)}
			for i := range b.pix {
				b.pix[i] = byte(17 * i)
			}
			got := k.outline(b, radius, nil)
			if want := referenceStroke(b, radius, strokePad(radius)); !bytes.Equal(want, got.pix) {
				t.Fatalf("stale radius or offsets at %g, width %d", radius, width)
			}
		}
	}
}

func TestStrokeEightPixels(t *testing.T) {
	for value := range 256 {
		row := strokeBytes(byte(value))
		for j := range 8 {
			want := byte((value>>j)&1) * 255
			if byte(row>>(8*j)) != want {
				t.Fatalf("mask %d at %d", value, j)
			}
		}
	}
}
