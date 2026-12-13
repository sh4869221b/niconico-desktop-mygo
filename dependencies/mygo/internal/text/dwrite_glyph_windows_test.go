//go:build windows && (amd64 || arm64)

package text

import (
	"bytes"
	"testing"
)

func TestDirectWriteExpandSubpixels(t *testing.T) {
	// All byte values, including equal channels, and rows that do not end
	// on word boundaries. Compare to writing into a separate zeroed RGBA buffer.
	for _, count := range []int{0, 1, 2, 13, 65537} {
		src := make([]byte, 3*count)
		for i := range count {
			src[3*i], src[3*i+1], src[3*i+2] = byte(i), byte(i>>8), byte(i*37+i>>8)
		}
		for _, level := range []float32{0, 0.35, 0.5, 0.999, 1} {
			for _, bgr := range []bool{false, true} {
				got := bytes.Repeat([]byte{0x7b}, 4*count)
				copy(got, src)
				expandSubpixels(got, level, bgr)
				want := make([]byte, 4*count)
				for i := range count {
					c := src[3*i : 3*i+3]
					if bgr {
						c = []byte{c[2], c[1], c[0]}
					}
					mean := (float32(c[0]) + float32(c[1]) + float32(c[2])) / 3
					for k := range 3 {
						want[4*i+k] = uint8(mean + (float32(c[k])-mean)*level + 0.5)
					}
					want[4*i+3] = uint8(mean + 0.5)
				}
				if !bytes.Equal(got, want) {
					t.Fatalf("coverage changed at length %d, level %g, BGR=%t", count, level, bgr)
				}
			}
		}
	}
}

func TestDirectWriteGlyphScratchBound(t *testing.T) {
	var e dwrite
	small := e.glyphPixels(4096)
	if large := e.glyphPixels(1 << 20); len(large) != 1<<20 || cap(e.scratch) > 256<<10 {
		t.Fatal("a large glyph left a large scratch buffer")
	}
	if next := e.glyphPixels(500); len(next) != 500 || &next[0] != &small[0] {
		t.Fatal("lost the small scratch buffer")
	}
}

// Repeated labels combine fallback fonts, masks, subpixels and color layers.
// Compare to a fresh recommendation and zeroed output storage at each scale.
func TestDirectWriteGlyphsAcrossScales(t *testing.T) {
	s := New()
	defer s.CloseEngine()
	e, ok := s.engine().(*dwrite)
	if !ok {
		t.Skip("DirectWrite is unavailable")
	}
	draw := func(g Glyph, scale float32, subpixel bool) bitmap {
		return e.glyph(g.Font, g.ID, scale, 0.5, 0, subpixel)
	}
	for _, size := range []float32{19, 52, 76} {
		l := s.Layout(Params{Text: "字Aa🍎🎨23", Style: Style{Family: "Arial", Size: size, Weight: 700, Lang: "ja"}})
		for _, g := range l.Lines[0].Glyphs {
			for _, scale := range []float32{1, 1.0019, 1.25, 1.5, 2} {
				for _, subpixel := range []bool{false, true} {
					clear(e.modes[:])
					e.scratch = nil
					fresh := draw(g, scale, subpixel)
					pix := bytes.Clone(fresh.pix)
					draw(g, scale+0.001, !subpixel)
					for i := range e.scratch {
						e.scratch[i] = 0xcd
					}
					got := draw(g, scale, subpixel)
					if got.w != fresh.w || got.h != fresh.h || got.left != fresh.left || got.top != fresh.top || got.subpixel != fresh.subpixel || got.color != fresh.color || !bytes.Equal(got.pix, pix) {
						t.Fatalf("glyph %d at %g DIP, scale %g, subpixel %t changed after reuse", g.ID, size, scale, subpixel)
					}
				}
			}
		}
	}
	e.forgetFonts()
	for _, m := range e.modes {
		if m.font != nil {
			t.Fatal("held a forgotten font")
		}
	}
}
