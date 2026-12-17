package text

import (
	"bytes"
	"math/rand/v2"
	"testing"

	"github.com/egoist/mygo/internal/scene"
)

func TestPackedOutline(t *testing.T) {
	rng := rand.New(rand.NewPCG(9843, 10777))
	for _, size := range []int{1, 2, 31, 63, 64, 65, 96, 127, 128, 129, 253, 256, 511, 2048, 256 << 10} {
		buf := make([]byte, size)
		for step := range 5 {
			for i := range buf {
				switch step {
				case 0:
					buf[i] = 0
				case 1:
					buf[i] = 255
				case 2:
					buf[i] = byte(i)
				case 3:
					buf[i] = byte(rng.Uint32())
				case 4:
					buf[i] = byte((i % 2) * 255)
					if rng.IntN(8) == 0 {
						buf[i] = byte(rng.Uint32())
					}
				}
			}
			area := bytes.Repeat([]byte{0xff}, 2*size+32)
			n := packOutline(area, buf)
			if n < 1 || n > size+size/4 {
				t.Fatalf("incorrect encoded size %d for %d pixels", n, size)
			}
			result := bytes.Repeat([]byte{13}, size)
			unpackOutline(result, area[:n:n])
			if !bytes.Equal(result, buf) {
				t.Fatalf("coverage changed at size %d, pattern %d", size, step)
			}
			if got := packOutline(area[:n-1:n-1], buf); got != 0 {
				t.Fatalf("partial write reported %d bytes", got)
			}
			if got := packOutline(area[:n:n], buf); got != n {
				t.Fatalf("exact fit wrote %d/%d bytes", got, n)
			}
		}
	}
}

func TestOverflowStrokeRestore(t *testing.T) {
	s := newSystem()
	s.EnableGlyphHints()
	s.frame = 300
	a := scene.NewAtlas(1, 4096, 4096)
	s.MaskAtlas = a
	h := s.labels.(*labelCache)
	e := new(retryEngine)
	s.eng = e
	f := &Font{Size: 48}
	key := glyphKey{font: f, id: 32, scale: 256, stroke: 64}
	s.places[placeKey{f, 256, false}] = placement{n: 1}
	s.glyphs[key] = &atlasEntry{GlyphImage: GlyphImage{OK: true}, used: s.frame}
	for i := range 128 {
		k := key
		k.id += uint32(i + 1)
		x, y, ok := a.Alloc(255, 255)
		if !ok {
			t.Fatal("mask atlas failed")
		}
		s.glyphs[k] = &atlasEntry{GlyphImage: GlyphImage{OK: true, W: 255, H: 255, X: uint16(x), Y: uint16(y)}, scale: 1, used: s.frame - 1}
	}
	h.save(s, a, false)
	if !h.mask.burst || h.mask.entries != nil {
		t.Fatal("first overflow should not allocate")
	}
	s.frame += 9
	h.expire(s.frame)
	for k, g := range s.glyphs {
		g.used = s.frame - 1
		if k == key {
			g.used = s.frame
		}
	}
	h.save(s, a, false)
	if h.mask.entries == nil || cap(h.mask.pixels) != phaseBytes {
		t.Fatal("repeated overflow not captured")
	}
	id := uint32(42_000)
	first := s.StrokeGlyph(f, id, 1, 0, 0, false, true, 12)
	if !first.OK || e.calls != 1 {
		t.Fatal(first, e.calls)
	}
	im := func(g GlyphImage) []byte {
		var p []byte
		for y := range int(g.H) {
			start := (int(g.Y)+y)*a.W + int(g.X)
			p = append(p, a.Pix[start:][:g.W]...)
		}
		return p
	}
	want := im(first)
	clear(e.scratch[:])
	clear(h.stroke)
	if len(h.mask.entries) != 1 || len(h.mask.pixels) > phaseBytes {
		t.Fatal("missing mask record")
	}
	var recorded glyphKey
	for k := range h.mask.entries {
		recorded = k
	}
	delete(s.glyphs, recorded)
	s.frame += 9
	h.expire(s.frame)
	second := s.StrokeGlyph(f, id, 1, 0, 0, false, true, 12)
	if !second.OK || e.calls != 1 || !bytes.Equal(im(second), want) || first.Left != second.Left || first.Top != second.Top || first.W != second.W || first.H != second.H {
		t.Fatal("restored coverage, bounds or number of engine calls differ", first, second, e.calls)
	}
	if _, ok := h.restore(s, recorded, 1.001); ok {
		t.Fatal("different scale accepted")
	}
	h.expire(s.frame + 8)
	if h.mask.burst || len(h.mask.entries) != 0 || h.mask.pixels != nil {
		t.Fatal("idle overflow sample not released")
	}
}

func TestOverflowStrokeLimits(t *testing.T) {
	h := labelCache{mask: phaseCache{burst: true, entries: make(map[glyphKey]savedPhase), pixels: make([]byte, 0, phaseBytes)}}
	g := GlyphImage{OK: true, W: 1, H: 1}
	pixels := []byte{125}
	for i := range 4100 {
		h.rememberStroke(glyphKey{stroke: 32, id: uint32(i)}, 1, g, pixels)
	}
	if len(h.mask.entries) != 4096 || len(h.mask.pixels) != 4096 {
		t.Fatal("did not bound mask entries")
	}
	clear(h.mask.entries)
	h.mask.pixels = h.mask.pixels[:0]
	large := GlyphImage{OK: true, W: 512, H: 512}
	p := bytes.Repeat([]byte{17}, 512*512)
	for i := range 24 {
		h.rememberStroke(glyphKey{stroke: 32, id: uint32(i)}, 1, large, p)
	}
	if len(h.mask.entries) != phaseBytes/(len(p)+len(p)/4) || len(h.mask.pixels) > phaseBytes || cap(h.mask.pixels) != phaseBytes {
		t.Fatal("mask byte budget was not respected")
	}
}

// Long gaps between large repacks still benefit from keeping the latest
// evictions. Switch to sampling only under sustained pressure.
func TestInfrequentOutlineEvictions(t *testing.T) {
	s := newSystem()
	s.EnableGlyphHints()
	s.MaskAtlas = scene.NewAtlas(1, 2048, 2048)
	h := s.labels.(*labelCache)
	k := glyphKey{stroke: 16}
	s.glyphs[k] = &atlasEntry{GlyphImage: GlyphImage{OK: true}}
	for i := range 24 {
		x, y, ok := s.MaskAtlas.Alloc(255, 255)
		if !ok {
			t.Fatal("fixture")
		}
		s.glyphs[glyphKey{stroke: 16, id: uint32(i + 1)}] = &atlasEntry{GlyphImage: GlyphImage{OK: true, X: uint16(x), Y: uint16(y), W: 255, H: 255}, scale: 1}
	}
	for index, frame := range []uint64{108, 134, 147, 241, 245, 248} {
		s.frame = frame
		h.expire(s.frame)
		for _, g := range s.glyphs {
			g.used = s.frame - 1
		}
		s.glyphs[k].used = s.frame
		h.save(s, s.MaskAtlas, false)
		if index < 4 && (h.mask.burst || len(h.mask.entries) != 24) {
			t.Fatalf("lost one-off evictions at frame %d", frame)
		}
		if index == 4 && (!h.mask.burst || h.mask.entries != nil) {
			t.Fatal("new sample allocated too early")
		}
		if index == 5 && (!h.mask.burst || cap(h.mask.pixels) != phaseBytes) {
			t.Fatal("did not enter sampling under pressure")
		}
	}
}

// Exercise the labeled stroke path, including the interface boundary.
// A small mask should use the stack even when sampling is available.
func BenchmarkLabelStrokeScratch(b *testing.B) {
	s := newSystem()
	s.EnableGlyphHints()
	s.eng = new(retryEngine)
	s.MaskAtlas = scene.NewAtlas(1, 32, 32)
	key := glyphKey{font: &Font{Size: 16}, id: 1, scale: 256, stroke: 64}
	b.ReportAllocs()
	for b.Loop() {
		s.MaskAtlas.Reset()
		if !s.rasterizeStroke(key, 1, 0, 4).OK {
			b.Fatal("could not rasterize outline")
		}
	}
}

func TestShareIdenticalOutlines(t *testing.T) {
	for _, x := range []uint8{1, 2, 4, 5} {
		k := glyphKey{font: &Font{Size: 19}, scale: 256, id: 12, subpixel: true, subX: x, stroke: 48}
		alt := k
		if x%3 == 1 {
			alt.subX++
		} else {
			alt.subX--
		}
		for _, changed := range []string{"no", "pixel", "scale", "width", "different glyph"} {
			h := labelCache{mask: phaseCache{burst: true, entries: make(map[glyphKey]savedPhase), pixels: make([]byte, 0, 4096)}}
			pix := make([]byte, 8*32)
			for i := range pix {
				if i%5 == 1 {
					pix[i] = 255
				} else if i%3 == 1 {
					pix[i] = byte(i)
				}
			}
			g := GlyphImage{W: 32, H: 8, OK: true, Left: -9}
			h.rememberStroke(k, 1, g, pix)
			n := len(h.mask.pixels)
			g.Left++
			scale := float32(1)
			switch changed {
			case "pixel":
				pix[len(pix)-1]++
			case "scale":
				scale += .001
			case "width":
				g.W, g.H = g.H, g.W
			case "different glyph":
				alt.id++
			}
			h.rememberStroke(alt, scale, g, pix)
			saved, ok := h.mask.entries[alt]
			if !ok || saved.image != g || (saved.offset == 0) != (changed == "no") || (n == len(h.mask.pixels)) != (changed == "no") {
				t.Fatal(x, changed, n, len(h.mask.pixels), saved)
			}
		}
	}
}
