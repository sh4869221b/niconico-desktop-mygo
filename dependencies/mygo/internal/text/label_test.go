package text

import (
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
		wantFill := s.Glyph(f, g.ID, 1, g.X, 0, true)
		wantStroke := s.StrokeGlyph(f, g.ID, 1, g.X, 0, true, 2)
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
