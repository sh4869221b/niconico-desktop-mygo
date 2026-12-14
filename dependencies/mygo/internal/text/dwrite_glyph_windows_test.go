//go:build windows && (amd64 || arm64)

package text

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unsafe"
)

func TestDirectWriteFamilyAfterRegistration(t *testing.T) {
	s := New()
	defer s.CloseEngine()
	e, ok := s.engine().(*dwrite)
	if !ok || e.factory5 == 0 {
		t.Skip("DirectWrite in-memory fonts unavailable")
	}
	font, err := os.ReadFile(filepath.Join(os.Getenv("SystemRoot"), "Fonts", "segoeui.ttf"))
	if err != nil {
		t.Skip("Segoe UI font file unavailable")
	}
	const alias = "MyGo Test Alternate"
	const list = "'" + alias + "', Arial"
	for range 2 {
		if name, custom := e.family(list); custom || name == alias {
			t.Fatalf("unexpected family before registration: %q, custom=%t", name, custom)
		}
	}
	if err := s.RegisterFont(font, alias); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{list, list, "Arial", list} {
		name, custom := e.family(want)
		if custom != (want == list) || (name == alias) != custom {
			t.Fatalf("family(%q) = %q, custom=%t after registration", want, name, custom)
		}
	}
}

func TestDirectWriteDrawingCopiesAndDropsBorrowedRuns(t *testing.T) {
	var d dwDrawing
	ids := []uint16{7, 9}
	widths := []float32{1.5, 2.25}
	offsets := []dwGlyphOffset{{1, 2}, {3, 4}}
	starts := []uint16{0, 0, 1}
	run := dwGlyphRun{glyphCount: 2, glyphIndices: &ids[0], glyphAdvances: &widths[0], glyphOffsets: &offsets[0]}
	desc := dwGlyphRunDescription{textLength: 3, clusterMap: &starts[0]}
	collect(&d, &run, &desc)
	clear(ids)
	clear(widths)
	clear(offsets)
	clear(starts)
	// More callbacks may grow each buffer before we consume the first.
	for range 31 {
		collect(&d, &run, &desc)
	}
	got := d.runs[0]
	if !slices.Equal(got.glyphs, []uint16{7, 9}) || !slices.Equal(got.advances, []float32{1.5, 2.25}) ||
		!slices.Equal(got.offsets, []dwGlyphOffset{{1, 2}, {3, 4}}) || !slices.Equal(got.clusters, []uint16{0, 0, 1}) {
		t.Fatal("lost original glyph run after another callback")
	}
	old := d.runs
	d.reset()
	if len(d.runs) != 0 || len(d.glyphs) != 0 || cap(d.glyphs) == 0 || old[0].glyphs != nil {
		t.Fatal("run references survived reset or ordinary scratch was discarded")
	}
	run.glyphOffsets, desc.clusterMap = nil, nil
	collect(&d, &run, &desc)
	if len(d.runs) != 1 || d.runs[0].offsets != nil || d.runs[0].clusters != nil || !slices.Equal(d.runs[0].glyphs, ids) {
		t.Fatal("reused an optional buffer from the previous draw")
	}
	d.clusters = make([]uint16, maxScratch+1)
	d.reset()
	if d.runs != nil || d.glyphs != nil || d.advances != nil || d.offsets != nil || d.clusters != nil {
		t.Fatal("retained oversized run buffers")
	}
}

func TestDirectWriteCommentGeometry(t *testing.T) {
	s := New()
	defer s.CloseEngine()
	if _, ok := s.engine().(*dwrite); !ok {
		t.Skip("DirectWrite is unavailable")
	}
	test := func() []byte {
		h := sha256.New()
		for _, text := range []string{
			"弾幕テスト 0012！\n　歌詞", "a\tB text おはよう！ \t", "字Ａ🧑‍💻🍎e\u0301",
			"שלום hello مرحبا", "여러 줄로 나눈 자막", strings.Repeat("A日", 61), "x",
		} {
			for i, width := range []float32{0, 87.25, 320.5} {
				p := Params{Text: text, Width: width, RTL: i == 1, KeepSpaces: i == 0,
					Style: Style{Family: "Arial", Size: 23.5, Weight: 700, Lang: "ja", LineHeight: 1.15}}
				if strings.HasPrefix(text, "여") {
					p.Style.Lang = "ko"
				}
				l := s.Shape(p)
				if len(l.Lines) == 0 || l.Width <= 0 {
					t.Fatal("missing text layout")
				}
				fmt.Fprintln(h, l.Width, l.Height, len(l.Lines))
				for _, line := range l.Lines {
					fmt.Fprintln(h, line.X, line.Y, line.Width, line.Height, line.Baseline, line.Ascent, line.Descent, line.Start, line.End, line.RTL)
					for _, g := range line.Glyphs {
						g.Font = nil // engine-specific pointer
						fmt.Fprintln(h, g)
					}
				}
			}
		}
		return h.Sum(nil)
	}
	want := test()
	if !bytes.Equal(want, test()) {
		t.Fatal("layout changed after reusing scratch")
	}
	t.Logf("layout-sha=%x", want)
}

func BenchmarkCommentShape(b *testing.B) {
	s := New()
	defer s.CloseEngine()
	e, ok := s.engine().(*dwrite)
	if !ok {
		b.Skip("DirectWrite is unavailable")
	}
	style := Style{Family: "Arial", Size: 52, Weight: 700, Lang: "ja", LineHeight: 1.15}
	for _, width := range []float32{0, 192} {
		text := []rune("弾幕テスト 0012！")
		b.Run(fmt.Sprint(width), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				e.resetScratch()
				if len(e.shapeText(text, style, nil, width, false, false)) == 0 {
					b.Fatal("missing layout")
				}
			}
		})
	}
}

func TestDirectWriteExpandSubpixels(t *testing.T) {
	// All byte values, including equal channels, and rows that do not end
	// on word boundaries. Compare to writing into a separate zeroed RGBA buffer.
	for _, count := range []int{0, 1, 2, 3, 4, 6, 7, 8, 9, 13, 14, 15, 16, 65537} {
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
