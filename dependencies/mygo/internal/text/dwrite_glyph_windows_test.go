//go:build windows && (amd64 || arm64)

package text

import (
	"bytes"
	"testing"
	"unsafe"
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

// Compare fractional and negative origins, including Y on color layers,
// with the typed calls to both DirectWrite factories.
func TestDirectWriteAnalysisArguments(t *testing.T) {
	s := New()
	defer s.CloseEngine()
	e, ok := s.engine().(*dwrite)
	if !ok || e.factory2 == 0 {
		t.Skip("DirectWrite factory 2 unavailable")
	}
	e.settings()
	layout := s.Layout(Params{Text: "Ag", Style: Style{Family: "Arial", Size: 41, Weight: 700}})
	glyph := layout.Lines[0].Glyphs[0]
	id := uint16(glyph.ID)
	var advance float32
	run := dwGlyphRun{fontFace: glyph.Font.native, fontEmSize: glyph.Font.Size, glyphCount: 1, glyphIndices: &id, glyphAdvances: &advance}
	factory3 := e.factory3
	defer func() { e.factory3 = factory3 }()
	for i, f := range []uintptr{e.factory2, factory3} {
		if f == 0 {
			continue
		}
		index := factory2CreateGlyphRunAnalysis
		e.factory3 = 0
		if i == 1 { // QueryInterface can return the same address for both.
			index = factory3CreateGlyphRunAnalysis
			e.factory3 = f
		}
		reference := method[func(this uintptr, run *dwGlyphRun, transform, rendering, measuring, gridFit, antialias uintptr, x, y float32, out *uintptr) uintptr](e.methods, f, index)
		for _, clearType := range []bool{false, true} {
			antialias, kind, bpp := uintptr(antialiasModeGrayscale), uintptr(textureAliased1x1), 1
			if clearType {
				antialias, kind, bpp = antialiasModeClearType, textureClearType3x1, 3
			}
			read := func(a uintptr) (dwRect, []byte) {
				t.Helper()
				defer release(a)
				var r dwRect
				if failed(call(a, glyphsGetAlphaTextureBound, kind, uintptr(unsafe.Pointer(&r)))) || r.right <= r.left || r.bottom <= r.top {
					t.Fatal("empty reference glyph")
				}
				buf := make([]byte, int(r.right-r.left)*int(r.bottom-r.top)*bpp)
				if failed(call(a, glyphsCreateAlphaTexture, kind, uintptr(unsafe.Pointer(&r)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))) {
					t.Fatal("cannot read glyph")
				}
				return r, buf
			}
			for _, at := range [][2]float32{{0, 0}, {1.0 / 6, 0}, {-4.5, 2.75}, {11.875, -8.25}} {
				x, y := at[0], at[1]
				var old uintptr
				if failed(reference(f, &run, 0, renderingModeNaturalSymmetric, measuringModeNatural, gridFitModeDefault, antialias, x, y, &old)) || old == 0 {
					t.Fatal("typed analysis failed")
				}
				want, coverage := read(old)
				a, r, ok := e.analyzeAs(&run, x, y, renderingModeNaturalSymmetric, gridFitModeDefault, clearType)
				if !ok {
					t.Fatal("analysis failed")
				}
				_, pixels := read(a)
				if r != want || !bytes.Equal(coverage, pixels) {
					t.Fatalf("method %d at %v, ClearType %t: different bounds or pixels", index, at, clearType)
				}
			}
		}
	}
}
