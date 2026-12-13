package text

import (
	"image"
	"testing"

	"github.com/egoist/mygo/internal/scene"
)

func TestRecentStrokeAtlasPressure(t *testing.T) {
	for _, tc := range []struct {
		name   string
		count  int
		used   uint64
		stroke uint16
		active bool
		grow   bool
	}{
		{"several phases", 12, 8, 32, true, true},
		{"few", 2, 8, 32, true, false},
		{"expired", 12, 5, 32, true, false},
		{"fill only", 12, 8, 0, true, false},
		{"no more outlines", 12, 8, 32, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &System{MaskAtlas: scene.NewAtlas(1, 64, 64), frame: 10, glyphs: make(map[glyphKey]*atlasEntry)}
			s.EnableGlyphHints()
			a := s.MaskAtlas
			for i := range tc.count {
				x, y, ok := a.Alloc(9, 9)
				if !ok {
					t.Fatal("fixture does not fit")
				}
				pix := make([]byte, 81)
				pix[0] = byte(i + 1)
				a.Put(x, y, 9, 9, pix, 9)
				key := glyphKey{id: uint32(i), subX: 1, stroke: tc.stroke}
				used := tc.used
				if tc.active && i == 0 {
					used = s.frame
				}
				s.glyphs[key] = &atlasEntry{GlyphImage{OK: true, X: uint16(x), Y: uint16(y), W: 9, H: 9}, used}
			}
			s.makeRoom(false, 100, image.Pt(10, 10), false)
			wantKept := 0
			if tc.active {
				wantKept = 1
			}
			if tc.grow {
				if a.W != 64 || a.H != 128 || len(s.glyphs) != tc.count {
					t.Fatalf("unexpected growth: %dx%d, %d glyphs", a.W, a.H, len(s.glyphs))
				}
				for key, e := range s.glyphs {
					if a.Pix[int(e.Y)*a.W+int(e.X)] != byte(key.id+1) {
						t.Fatal("lost atlas pixels")
					}
				}
			} else if a.W != 64 || a.H != 64 || len(s.glyphs) != wantKept {
				t.Fatal("changed ordinary eviction")
			}
		})
	}
}

func TestSubpixelAtlasGrowthNeedsOutlinedText(t *testing.T) {
	for _, outlined := range []bool{false, true} {
		s := &System{ColorAtlas: scene.NewAtlas(4, 64, 64), frame: 6, glyphs: make(map[glyphKey]*atlasEntry)}
		s.EnableGlyphHints()
		a := s.ColorAtlas
		for i := range 12 {
			x, y, ok := a.Alloc(9, 9)
			if !ok {
				t.Fatal("fixture does not fit")
			}
			s.glyphs[glyphKey{id: uint32(i), subpixel: true, subX: 1}] = &atlasEntry{GlyphImage{OK: true, Subpixel: true, X: uint16(x), Y: uint16(y), W: 9, H: 9}, 5}
		}
		if outlined {
			s.glyphs[glyphKey{id: 1, subpixel: true, stroke: 32}] = &atlasEntry{GlyphImage{OK: true, W: 9, H: 9}, 6}
		}
		s.transient = map[uint64]GlyphImage{1: {OK: true}}
		s.makeRoom(true, 100, image.Pt(10, 10), false)
		if (a.H == 128) != outlined || a.W != 64 || !s.transient[1].OK {
			t.Fatal("incorrect color atlas growth or lost mask", outlined)
		}
	}
}

func TestGrowingLabelAtlasKeepsPixelsAndMaximum(t *testing.T) {
	a := scene.NewAtlas(1, 64, 1024)
	x, y, ok := a.Alloc(1, 1)
	if !ok {
		t.Fatal("fixture does not fit")
	}
	a.Put(x, y, 1, 1, []byte{17}, 1)
	for _, h := range []int{1792, 3136, scene.MaxAtlasSize} {
		gen := a.Generation()
		if !a.GrowRows() || a.W != 64 || a.H != h || a.Generation() == gen || a.Pix[y*a.W+x] != 17 {
			t.Fatalf("unexpected atlas after growth to %d rows", h)
		}
	}
	if a.GrowRows() {
		t.Fatal("height limit changed")
	}
	color := scene.NewAtlas(4, 64, 1024)
	if !color.GrowRows() || color.H != 2048 {
		t.Fatal("short color atlas growth would trigger another full upload")
	}
}

func TestGlyphHintsRespectCollisionsAndEviction(t *testing.T) {
	s := newSystem()
	s.EnableGlyphHints()
	f := &Font{Size: 24}
	k := glyphKey{font: f, id: 42, scale: 256, stroke: 32}
	other := k
	other.shade = Thick
	s.glyphs[k] = &atlasEntry{GlyphImage: GlyphImage{OK: true, W: 5, H: 5}}
	s.glyphs[other] = &atlasEntry{GlyphImage: GlyphImage{OK: true, W: 6, H: 6}}
	for _, key := range []glyphKey{k, k, other, other, k} {
		if s.lookupGlyph(key) != s.glyphs[key] {
			t.Fatal("reused a different rendering")
		}
	}
	s.frame = 10
	s.makeRoom(false, 0, image.Point{}, false)
	if s.lookupGlyph(k) != nil {
		t.Fatal("stale hint after atlas eviction")
	}
	s.glyphs[k] = &atlasEntry{}
	s.lookupGlyph(k)
	s.Reuse()
	if s.lookupGlyph(k) != nil {
		t.Fatal("stale hint after text system reuse")
	}
}
