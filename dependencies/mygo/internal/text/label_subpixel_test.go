package text

import (
	"bytes"
	"math/rand/v2"
	"testing"

	"github.com/egoist/mygo/internal/scene"
)

// Scalar RGB reference independent of the two-pixel reconstruction.
func shiftedReference(src []byte, w, delta int) []byte {
	want := make([]byte, w*4)
	for i := range w {
		var sum int
		for c := range 3 {
			j := i*3 + c + delta
			if j >= 0 && j < len(src)/4*3 {
				value := src[j/3*4+j%3]
				want[i*4+c] = value
				sum += int(value)
			}
		}
		want[i*4+3] = byte((sum + 1) / 3)
	}
	return want
}

func TestPackCoverage(t *testing.T) {
	r := rand.New(rand.NewPCG(23, 124))
	for w := 1; w <= 256; w++ {
		image := make([]byte, w*4)
		for i := range image {
			image[i] = byte(r.Uint32())
		}
		orig := shiftedReference(image, w, 0)
		p := bytes.Repeat([]byte{0xff}, packedStride(w))
		if !packCoverage(p, orig) {
			t.Fatal("pack", w)
		}
		for width := max(1, w-2); width <= w+1; width++ {
			for delta := -2; delta <= 2; delta++ {
				dst := bytes.Repeat([]byte{0x7b}, width*4)
				unpackCoverage(dst, p, delta)
				if !bytes.Equal(dst, shiftedReference(image, width, delta)) {
					t.Fatal("reconstruction", w, width, delta)
				}
			}
		}
		orig[len(orig)-1] ^= 1
		if packCoverage(p, orig) {
			t.Fatal("failed alpha", w)
		}
	}
}

func TestVerifiedSubpixelCache(t *testing.T) {
	s := newSystem()
	s.EnableGlyphHints()
	s.frame = 12
	a := scene.NewAtlas(4, 2048, 2048)
	s.ColorAtlas = a
	h := s.labels.(*labelCache)
	c := &h.color
	f := &Font{Size: 52, thin: true}
	key := glyphKey{font: f, id: 42, subpixel: true, scale: 256}
	active := &atlasEntry{GlyphImage: GlyphImage{OK: true}, used: s.frame}
	s.glyphs[glyphKey{font: f, id: 42, subpixel: true, stroke: 32}] = active
	// More than 4 MiB of recent, evictable color images.
	for i := range 17 {
		x, y, ok := a.Alloc(256, 256)
		if !ok {
			t.Fatal("fixture too large")
		}
		k := key
		k.id += uint32(i + 1)
		s.glyphs[k] = &atlasEntry{GlyphImage: GlyphImage{OK: true, Subpixel: true, W: 256, H: 256, X: uint16(x), Y: uint16(y)}, used: s.frame - 1, scale: 1}
	}
	h.save(s, a, true)
	if c.entries != nil || c.pixels != nil {
		t.Fatal("allocated a sample on a single repack")
	}
	s.frame++
	active.used = s.frame
	h.save(s, a, true)
	if c.entries == nil || cap(c.pixels) > 4<<20 {
		t.Fatal("invalid sample capacity")
	}

	b := bitmap{left: -1, top: -7, w: 5, h: 3, pix: make([]byte, 60), subpixel: true}
	for i := range b.pix {
		b.pix[i] = byte(i*43 + 17)
	}
	b.pix = shiftedReference(b.pix, b.w*b.h, 0)
	original := bytes.Clone(b.pix)
	c.record(key, 1, b)
	var want []byte
	for i := range b.h {
		want = append(want, shiftedReference(b.pix[i*20:][:20], 6, -1)...)
	}
	clear(b.pix) // the font engine can overwrite its scratch at once
	k := key
	k.subX = 2
	b.w, b.pix = 6, bytes.Clone(want)
	c.record(k, 1, b)
	if len(c.pixels) != packedStride(5)*3 || c.entries[k].sourceW != 5 {
		t.Fatal("an exact shift should share storage")
	}
	if _, ok := h.restore(s, k, 1.001); ok {
		t.Fatal("reused a different actual scale")
	}
	if _, ok := h.restore(s, glyphKey{font: f, id: 42, subpixel: true, scale: 256, subX: 4}, 1); ok {
		t.Fatal("inferred an unverified phase")
	}

	// A single alpha byte differs. It cannot be shared or packed, even
	// though the RGB channels and bearings would permit the shift.
	other := key
	other.subX = 4
	b.pix = b.pix[:0]
	for i := range b.h {
		b.pix = append(b.pix, shiftedReference(original[i*20:][:20], 6, -2)...)
	}
	b.pix[len(b.pix)-1] ^= 1
	c.record(other, 1, b)
	clear(b.pix)
	if _, ok := c.entries[other]; ok || len(c.pixels) != packedStride(5)*3 {
		t.Fatal("accepted inexact alpha")
	}
	e := new(retryEngine)
	s.eng, s.subpixel = e, true
	s.places[placeKey{f, 256, true}] = placement{n: 6, round: true}
	for _, item := range []struct {
		k    glyphKey
		want []byte
	}{{k, want}, {key, original}} {
		g := s.Glyph(f, item.k.id, 1, float32(item.k.subX)/6, 0, true, true)
		stride := int(g.W) * 4
		if e.calls != 0 || !g.OK || !g.Subpixel || !g.Thin || stride*b.h != len(item.want) || int(g.H) != b.h || g.Left != -1 || g.Top != -7 {
			t.Fatalf("bad restored glyph %+v", g)
		}
		for y := range b.h {
			off := ((int(g.Y)+y)*a.W + int(g.X)) * 4
			if !bytes.Equal(a.Pix[off:][:stride], item.want[y*stride:][:stride]) {
				t.Fatalf("coverage changed at row %d", y)
			}
		}
	}

	large := bitmap{w: 256, h: 256, subpixel: true, pix: make([]byte, 256*256*4)}
	for range 25 {
		key.id += 1
		c.record(key, 1, large)
	}
	if len(c.entries) != 2+(phaseBytes-packedStride(5)*3)/(packedStride(256)*256) || len(c.pixels) > 4<<20 || cap(c.pixels) > 4<<20 {
		t.Fatalf("cache size %d, entries %d", len(c.pixels), len(c.entries))
	}
	// A position never seen before must go through the font engine. A
	// following eviction may reuse that result at the same scale only.
	missing := k
	missing.subX = 5
	for i, scale := range []float32{1, 1, 1.001} {
		delete(s.glyphs, missing)
		s.clearFastGlyphs() // eviction also invalidates the direct-mapped cache
		g := s.Glyph(f, missing.id, scale, 5.0/6, 0, true, true)
		wantCalls, first := 1, byte(10)
		if i == 2 {
			wantCalls, first = 2, 42
		}
		if !g.OK || e.calls != wantCalls || a.Pix[(int(g.Y)*a.W+int(g.X))*4] != first {
			t.Fatalf("phase 5 at scale %g: calls %d, glyph %+v", scale, e.calls, g)
		}
		clear(e.scratch[:])
	}
	clear(c.entries)
	c.pixels = c.pixels[:0]
	small := bitmap{w: 1, h: 1, pix: []byte{0, 0, 0, 0}, subpixel: true}
	for range 4100 {
		key.id++
		c.record(key, 1, small)
	}
	if len(c.entries) != 4096 {
		t.Fatalf("recorded %d entries for tiny glyphs", len(c.entries))
	}
	h.expire(s.frame + 9)
	if c.burst || c.entries != nil || c.pixels != nil {
		t.Fatal("retained the sample after an idle interval")
	}
}
