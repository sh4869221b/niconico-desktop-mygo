package text

import (
	"reflect"
	"testing"

	"github.com/egoist/mygo/internal/scene"
)

func TestCachedLabelUsesSamePlacementAndClip(t *testing.T) {
	s := New()
	s.engine()
	s.EnableGlyphHints()
	s.frame = 9
	f := &Font{Size: 24}
	s.subpixel = true
	s.places[placeKey{f, 256, true}] = placement{n: 4, round: true}
	line := Line{Baseline: 17, Glyphs: []Glyph{
		{Font: f, X: -20, ID: 4, Advance: 1, Size: 10},
		{Font: f, X: 1.95, ID: 5, Y: 17},
		{Font: f, X: 5.2, ID: 6, Y: 18.2},
		{Font: f, X: 10.9, ID: 7, Y: 17},
		{Font: f, X: 15.2, ID: 8, Y: 17},
	}}
	for i, phase := range []uint8{0, 1, 0} {
		key := glyphKey{font: f, id: uint32(i + 5), scale: 256, subX: phase, subpixel: true, stroke: 32}
		s.glyphs[key] = &atlasEntry{GlyphImage: GlyphImage{OK: true, Left: -2, W: 3, H: 4}}
		if i < 2 {
			key.stroke = 0
			s.glyphs[key] = &atlasEntry{GlyphImage: GlyphImage{OK: true, Left: 0, W: 1, H: 2, Subpixel: true}}
		}
	}
	box := scene.Rect{Y: 2.5}
	clip := scene.Rect{W: 10, H: 30}
	var buf [4]LabelGlyph
	lookup := func(n int) []LabelGlyph {
		out, _ := s.CachedLabel(buf[:n], &line, box, clip, 1, 2, 0, true)
		return out
	}
	if lookup(2) != nil {
		t.Fatal("short scratch returned an incomplete label")
	}
	buf[2].Fill.OK = true
	got := lookup(len(buf))
	if len(got) != 3 || got[0].Index != 1 || got[1].Index != 2 || got[2].Index != 3 || !got[2].Stroke.OK || got[2].Fill.OK {
		t.Fatal("unexpected clipped label", got)
	}
	for i := 0; i < 2; i++ {
		g := line.Glyphs[got[i].Index]
		wantFill := s.Glyph(f, g.ID, 1, g.X, 0, true, true)
		wantStroke := s.StrokeGlyph(f, g.ID, 1, g.X, 0, true, true, 2)
		if got[i].Pen != g.X || got[i].Baseline != s.Baseline(box.Y+g.Y) || got[i].Fill != wantFill || got[i].Stroke != wantStroke {
			t.Fatalf("different placement for %d: %+v", i, got[i])
		}
	}
	for _, e := range s.glyphs {
		if e.used != s.frame {
			t.Fatal("a visible glyph could be evicted")
		}
	}
	line.Glyphs[1].ID = 9
	if lookup(len(buf)) != nil {
		t.Fatal("a miss must use the original painter")
	}
}

func TestCenteredLabelFromExtent(t *testing.T) {
	s := New()
	defer s.CloseEngine()
	for _, content := range []string{
		"日本語の字幕 ABCxyz ！", "二行目を\n　中央に配置",
		"a\tb👨‍👦\r\n続き", "a\n\n123", "a e\u0301\n1234567", "abc مرحبا 42",
		"abc\u00a0", "x\u00ady", "a\u2028b", "가나다", "x\r",
		"שלום", " مرحبا\n123", "trailing space \n末尾", "空白　", "x\t",
		"abc \r\ndef", "a \u2028b", "a\u2029 b", "ABC\vD",
	} {
		for _, size := range []float32{12, 37.25, 72.5} {
			q := Params{Text: content, Style: Style{Family: "Arial", Lang: "ja", Size: size, Weight: 700, LineHeight: 1.15}, KeepSpaces: true}
			measured := s.Layout(q)
			original := s.Shape(q)
			for _, width := range []float32{measured.Width + 0.5, 219.375, 7.5} {
				p := Params{Text: content, Style: q.Style, Width: width, NoWrap: true, Align: Center}
				want := s.Shape(p)
				got := s.CenterLabel(measured, content, q.Style, width)
				if got == nil {
					if content == "日本語の字幕 ABCxyz ！" || content == "二行目を\n　中央に配置" {
						t.Fatalf("could not reuse %q at width %.2f and size %.2f", content, width, size)
					}
					got = s.Layout(p)
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("different centered layout for %q, width %.2f, size %.2f", content, width, size)
				}
				if s.Layout(p) != got {
					t.Fatalf("centered layout not cached for %q", content)
				}
			}
			if !reflect.DeepEqual(measured, original) {
				t.Fatalf("modified measurement %q", content)
			}
		}
	}
}

func TestCenterLabelUsesWarmMeasureAndRejectsStaleLayout(t *testing.T) {
	s := New()
	defer s.CloseEngine()
	style := Style{Family: "Arial", Size: 24}
	m := s.Layout(Params{Text: "abc", Style: style, KeepSpaces: true})
	if s.CenterLabel(m, "xyz", style, 100) != nil || s.CenterLabel(m, "abc", style, m.Width) != nil {
		t.Fatal("reused an unrelated layout or skipped necessary alignment")
	}
	got := s.CenterLabel(nil, "abc", style, 100.25)
	if got == nil || got != s.Layout(Params{Text: "abc", Style: style, Width: 100.25, NoWrap: true, Align: Center}) {
		t.Fatal("did not reuse a prepared layout")
	}
}
