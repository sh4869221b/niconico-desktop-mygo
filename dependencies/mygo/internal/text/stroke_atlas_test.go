package text

import (
	"bytes"
	"image"
	"testing"

	"github.com/egoist/mygo/internal/scene"
)

// This engine reuses its pixels and distinguishes scales that round to
// the same atlas key. It should only be called once for a normal retry.
type retryEngine struct {
	engine
	calls   int
	scratch [4]byte
}

func (e *retryEngine) glyph(_ *Font, _ uint32, scale, _ float32, _ Shade, subpixel bool) bitmap {
	e.calls++
	e.scratch = [4]byte{10, 20, 30, 20}
	if scale != 1 {
		e.scratch[0] = 42
	}
	return bitmap{w: 1, h: 1, pix: e.scratch[:], subpixel: subpixel}
}

func TestLabelRetryOwnsFailedGlyphUntilNewFrame(t *testing.T) {
	for _, scale := range []float32{1, 1.0019} {
		s := newSystem()
		e := new(retryEngine)
		s.eng, s.subpixel = e, true
		s.EnableGlyphHints()
		f := &Font{Size: 28}
		s.places[placeKey{f, 256, true}] = placement{n: 1}
		a := scene.NewAtlas(4, 16, 16)
		s.ColorAtlas = a
		if _, _, ok := a.Alloc(15, 15); !ok {
			t.Fatal("could not fill atlas")
		}
		if g := s.Glyph(f, 3, 1, 0, 0, true); g.OK || !s.Full() {
			t.Fatal("missing full-atlas retry")
		}
		clear(e.scratch[:])
		s.MakeRoom()
		g := s.Glyph(f, 3, scale, 0, 0, true)
		calls, want := 1, []byte{10, 20, 30, 20}
		if scale != 1 {
			calls, want[0] = 2, 42
		}
		if !g.OK || !g.Subpixel || e.calls != calls || !bytes.Equal(a.Pix[:4], want) {
			t.Fatalf("scale %g: glyph %+v, calls %d, pixels %v", scale, g, e.calls, a.Pix[:4])
		}
		s.BeginFrame()
		if h := s.labels.(*labelCache); len(h.retry) != 0 || h.retryBytes != 0 {
			t.Fatal("kept failed images across frames")
		}
	}
}

func TestLabelWorkBuffers(t *testing.T) {
	h := new(labelCache)
	for i := range 4 {
		k := glyphKey{id: uint32(i)}
		data := bytes.Repeat([]byte{byte(i + 1)}, 60<<10)
		h.keep(k, 1, bitmap{pix: data})
		clear(data)
	}
	for i := range 4 {
		b := h.retry[retryKey{glyphKey{id: uint32(i)}, 1}]
		if !bytes.Equal(b.pix, bytes.Repeat([]byte{byte(i + 1)}, 60<<10)) {
			t.Fatalf("growing retry storage overwrote image %d", i)
		}
	}
	h.keep(glyphKey{id: 99}, 1, bitmap{pix: make([]byte, 4<<20)})
	if len(h.retry) != 4 || h.retryBytes != 4*(60<<10) {
		t.Fatal("retry byte bound changed")
	}
	h.expire(1)
	if len(h.retry) != 0 || cap(h.retryPixels) == 0 || len(h.retryPixels) != 0 {
		t.Fatal("only empty storage should survive a frame")
	}
	h.expire(10)
	if h.retryPixels != nil || h.retry != nil {
		t.Fatal("idle retry storage was retained")
	}
	// Reuse dirty work space at different sizes, with zero padding and
	// no alias between the output and the padded coverage image.
	for _, w := range []int{102, 84, 117} {
		b := bitmap{w: w, h: 81, pix: bytes.Repeat([]byte{255}, w*81)}
		want := strokeBitmap(b, 4)
		pad := strokePad(4)
		n := want.w*want.h + (want.w+2*pad)*(want.h+2*pad)
		got := strokeInto(b, 4, h.strokeSpace(n))
		if !bytes.Equal(got.pix, want.pix) || cap(got.pix) != len(got.pix) {
			t.Fatal("stale coverage in recycled outline")
		}
	}
	if h.strokeSpace((256<<10)+1) != nil {
		t.Fatal("oversized strokes should use temporary memory")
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
			s.glyphs[k] = &atlasEntry{GlyphImage: GlyphImage{OK: true, X: uint16(x), Y: uint16(y), W: 9, H: 9, Left: -3, Subpixel: color}, scale: 1, used: 8}
		}
		s.labels.save(s, a, color)
		if _, ok := s.labels.restore(s, key, 1); ok {
			t.Fatal("remembered phases without active outlines")
		}
		s.glyphs[glyphKey{id: 11, stroke: 32, subpixel: true}] = &atlasEntry{GlyphImage: GlyphImage{OK: true}, scale: 1, used: s.frame}
		s.labels.save(s, a, color)
		a.Reset()
		if _, ok := s.labels.restore(s, key, 1.0019); ok {
			t.Fatal("reused an image at a different scale in the same 1/256 bucket")
		}
		if _, _, ok := a.Alloc(63, 63); !ok {
			t.Fatal("fixture did not fill atlas")
		}
		if g, ok := s.labels.restore(s, key, 1); !ok || g.OK || !s.Full() {
			t.Fatal("lost full-atlas retry")
		}
		s.BeginFrame()
		a.Reset()
		for i := 9; i >= 0; i-- {
			key.id = uint32(i)
			g, ok := s.labels.restore(s, key, 1)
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
		if _, ok := s.labels.restore(s, key, 1); ok {
			t.Fatal("aliased two subpixel positions")
		}
		key.subX--
		s.frame += 9
		s.BeginFrame()
		if _, ok := s.labels.restore(s, key, 1); ok {
			t.Fatal("kept stale phases")
		}
	}
}

func TestEvictedBitmapSurvivesFullAtlasRetry(t *testing.T) {
	for _, color := range []bool{false, true} {
		s := newSystem()
		s.EnableGlyphHints()
		s.frame = 10
		s.MaskAtlas, s.ColorAtlas = scene.NewAtlas(1, 16, 16), scene.NewAtlas(4, 16, 16)
		h := s.labels.(*labelCache)
		cache, a := &h.mask, s.MaskAtlas
		key := glyphKey{font: &Font{Size: 18}, id: 1, stroke: 32, subpixel: true, scale: 256}
		if color {
			cache, a, key.stroke = &h.color, s.ColorAtlas, 0
		}
		pixels := bytes.Repeat([]byte{23, 128, 0, 98}, 4*a.BPP)
		image := GlyphImage{OK: true, Subpixel: color, W: 4, H: 4, Left: -2, Top: -3}
		cache.pixels = bytes.Clone(pixels)
		cache.entries = map[glyphKey]savedPhase{key: {image: image, scale: 1}}
		a.Alloc(15, 15)
		if g, ok := h.restore(s, key, 1); !ok || g.OK || !s.Full() {
			t.Fatal("missing full-atlas retry")
		}
		clear(cache.pixels)
		s.MakeRoom()
		if _, ok := h.restore(s, key, 1.001); ok {
			t.Fatal("retried an image measured at a different scale")
		}
		g, ok := h.restore(s, key, 1)
		if !ok || g != image {
			t.Fatal("lost the prepared image during a repack", g)
		}
		for y := range 4 {
			if !bytes.Equal(a.Pix[y*a.W*a.BPP:][:4*a.BPP], pixels[y*4*a.BPP:][:4*a.BPP]) {
				t.Fatal("redrawn or overwritten coverage")
			}
		}
		s.BeginFrame()
		if _, ok := h.restore(s, key, 1); ok {
			t.Fatal("kept an image past the retry")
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
