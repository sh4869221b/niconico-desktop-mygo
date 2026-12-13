package text

import (
	"bytes"
	"encoding/binary"
	"math/bits"
)

// Keep the small buffer on this side of the labelBitmaps interface so
// passing it to the cache doesn't allocate one buffer per glyph.
func (h *labelCache) drawStroke(s *System, k glyphKey, scale float32, b bitmap, r float32, x, y int) GlyphImage {
	pad := strokePad(r)
	w, height := b.w+2*pad, b.h+2*pad
	var small [64 * 64]byte
	buf := small[:]
	if size := (w + 2*pad) * (height + 2*pad); size > len(buf) {
		buf = h.strokeSpace(size + w*height)
	}
	mask := s.strokes.outline(b, r, buf)
	g := s.putStroke(x, y, mask)
	h.rememberStroke(k, scale, g, mask.pix)
	return g
}

// Keep only outlines that fit the existing byte and entry budgets.
// A miss always follows normal rasterization and atlas allocation.
func (h *labelCache) rememberStroke(k glyphKey, scale float32, g GlyphImage, pix []byte) {
	c := &h.mask
	// Even a fully opaque block needs two bits per pixel.
	if !c.burst || c.entries == nil || len(c.entries) >= phaseEntries ||
		len(pix) > 256<<10 || len(pix)/4 > cap(c.pixels)-len(c.pixels) {
		return
	}
	if _, ok := c.entries[k]; ok {
		return
	}
	n := packOutline(c.pixels[len(c.pixels):cap(c.pixels)], pix)
	if n == 0 {
		return
	}
	// At six positions per pixel, neighboring phases 1/2 and 4/5
	// often have the same outline. Share only verified bytes, keeping
	// separate metrics and atlas entries for the two positions.
	if k.subpixel && k.subX < 6 && k.subX%3 != 0 {
		alt := k
		if k.subX%3 == 1 {
			alt.subX++
		} else {
			alt.subX--
		}
		if other, ok := c.entries[alt]; ok && other.packedStroke && other.scale == scale && other.image.W == g.W && other.image.H == g.H {
			data := c.pixels[len(c.pixels) : len(c.pixels)+n]
			old := c.pixels[other.offset:]
			if len(old) >= n && bytes.Equal(data, old[:n]) {
				c.entries[k] = savedPhase{image: g, scale: scale, packedStroke: true, offset: other.offset}
				return
			}
		}
	}
	c.entries[k] = savedPhase{image: g, scale: scale, offset: uint32(len(c.pixels)), packedStroke: true}
	c.pixels = c.pixels[:len(c.pixels)+n]
}

// In each group of 64 pixels encode ink and partial coverage as two
// bitsets. Only the partial pixels need individual bytes. Keep the
// short tail unchanged. On overflow the caller discards this write.
func packOutline(dst, src []byte) int {
	n := 0
	for len(src) >= 64 {
		var ink, partial uint64
		for j := 0; j < 64; j += 8 {
			p := binary.LittleEndian.Uint64(src[j:])
			ink |= coverageBits(p) << j
			partial |= coverageBits(^p) << j
		}
		partial &= ink
		if n+16+bits.OnesCount64(partial) > len(dst) {
			return 0
		}
		binary.LittleEndian.PutUint64(dst[n:], ink)
		binary.LittleEndian.PutUint64(dst[n+8:], partial)
		n += 16
		for partial != 0 {
			i := bits.TrailingZeros64(partial)
			dst[n] = src[i]
			n++
			partial &= partial - 1
		}
		src = src[64:]
	}
	if n+len(src) > len(dst) {
		return 0
	}
	return n + copy(dst[n:], src)
}

// Recover the exact 8-bit coverage, including the tail.
func unpackOutline(dst, src []byte) {
	for len(dst) >= 64 {
		partial := binary.LittleEndian.Uint64(src[8:])
		for j := 0; j < 8; j++ {
			binary.LittleEndian.PutUint64(dst[j*8:], strokeBytes(src[j]))
		}
		src = src[16:]
		for partial != 0 {
			dst[bits.TrailingZeros64(partial)] = src[0]
			src = src[1:]
			partial &= partial - 1
		}
		dst = dst[64:]
	}
	copy(dst, src)
}
