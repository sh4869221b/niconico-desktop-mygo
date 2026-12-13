package text

import (
	"bytes"
	"image"
	"testing"

	"github.com/egoist/mygo/internal/scene"
)

func TestLabelRetryOwnsFailedGlyphUntilNewFrame(t *testing.T) {
	s := newSystem()
	s.EnableGlyphHints()
	key := glyphKey{font: &Font{Size: 28}, id: 3, scale: 256, subpixel: true}
	b := bitmap{w: 1, h: 1, pix: []byte{10, 20, 30, 20}, subpixel: true}
	h := s.glyphHints
	h.keep(h, key, b)
	clear(b.pix)
	h.keep(h, key, b)
	s.MakeRoom()
	if got := s.tryBitmap(key, 1, 0); !got.subpixel || !bytes.Equal(got.pix, []byte{10, 20, 30, 20}) || h.retryBytes != 4 {
		t.Fatal("lost or overwritten retry", got)
	}
	s.BeginFrame()
	if len(h.retry) != 0 || h.retryBytes != 0 {
		t.Fatal("kept failed images across frames")
	}
}

func TestRestoreEvictedPositions(t *testing.T) {
	for _, color := range []bool{false, true} {
		s := newSystem()
		s.EnableGlyphHints()
		s.frame = 10
		s.MaskAtlas, s.ColorAtlas = scene.NewAtlas(1, 64, 64), scene.NewAtlas(4, 64, 64)
		a := s.MaskAtlas
		key := glyphKey{font: &Font{Size: 20}, stroke: 32, scale: 256, subpixel: true}
		if color {
			a, key.stroke = s.ColorAtlas, 0
		}
		for i := range 10 {
			x, y, ok := a.Alloc(9, 9)
			if !ok {
				t.Fatal("fixture does not fit")
			}
			a.Put(x, y, 9, 9, bytes.Repeat([]byte{byte(i + 1)}, 81*a.BPP), 9*a.BPP)
			k := key
			k.id = uint32(i)
			s.glyphs[k] = &atlasEntry{GlyphImage{OK: true, X: uint16(x), Y: uint16(y), W: 9, H: 9, Left: -3, Subpixel: color}, 8}
		}
		s.savePhases(a, color)
		if _, ok := s.restorePhase(key); ok {
			t.Fatal("remembered phases without active outlines")
		}
		s.glyphs[glyphKey{id: 11, stroke: 32, subpixel: true}] = &atlasEntry{GlyphImage{OK: true}, s.frame}
		s.savePhases(a, color)
		a.Reset()
		if _, _, ok := a.Alloc(63, 63); !ok {
			t.Fatal("fixture did not fill atlas")
		}
		if g, ok := s.restorePhase(key); !ok || g.OK || !s.Full() {
			t.Fatal("lost full-atlas retry")
		}
		s.BeginFrame()
		a.Reset()
		for i := 9; i >= 0; i-- {
			key.id = uint32(i)
			g, ok := s.restorePhase(key)
			if !ok || !g.OK || g.Subpixel != color || g.Left != -3 || g.W != 9 || g.H != 9 {
				t.Fatal("incorrect restored geometry", g)
			}
			for y := range 9 {
				start := ((int(g.Y)+y)*a.W + int(g.X)) * a.BPP
				if !bytes.Equal(a.Pix[start:][:9*a.BPP], bytes.Repeat([]byte{byte(i + 1)}, 9*a.BPP)) {
					t.Fatal("incorrect restored texels")
				}
			}
		}
		key.subX++
		if _, ok := s.restorePhase(key); ok {
			t.Fatal("aliased two subpixel positions")
		}
		key.subX--
		s.frame += 9
		s.BeginFrame()
		if _, ok := s.restorePhase(key); ok {
			t.Fatal("kept stale phases")
		}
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
	if edge, fill := s.lookupLabel(k); edge != s.glyphs[k] || fill != nil {
		t.Fatal("missing fill")
	}
	filled, otherFilled := k, other
	filled.stroke, otherFilled.stroke = 0, 0
	s.glyphs[filled], s.glyphs[otherFilled] = &atlasEntry{}, &atlasEntry{}
	for _, key := range []glyphKey{k, k, other, other, k} {
		want := key
		want.stroke = 0
		if edge, fill := s.lookupLabel(key); edge != s.glyphs[key] || fill != s.glyphs[want] {
			t.Fatal("reused a different rendering")
		}
	}
	s.frame = 10
	s.makeRoom(false, 0, image.Point{}, false)
	if edge, fill := s.lookupLabel(k); edge != nil || fill != nil {
		t.Fatal("stale hint after atlas eviction")
	}
	s.glyphs[k] = &atlasEntry{}
	s.lookupLabel(k)
	s.Reuse()
	if edge, fill := s.lookupLabel(k); edge != nil || fill != nil {
		t.Fatal("stale hint after text system reuse")
	}
}
