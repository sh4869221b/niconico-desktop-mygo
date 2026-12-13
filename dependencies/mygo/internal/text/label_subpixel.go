package text

import (
	"bytes"
	"encoding/binary"
)

// record keeps the exact output of a subpixel font call while the recent
// images of a large burst exceed the phase cache. The original pixels are
// immutable until the whole sample is discarded. No links between shifts.
func (c *phaseCache) record(k glyphKey, scale float32, b bitmap) {
	if !k.subpixel || k.stroke != 0 || k.shadow != 0 || b.color || !b.subpixel ||
		b.w <= 0 || b.h <= 0 || b.w > 256 || b.h > 256 || len(b.pix) != 4*b.w*b.h || len(c.entries) >= 4096 {
		return
	}
	if _, ok := c.entries[k]; ok {
		return
	}
	image := GlyphImage{OK: true, Subpixel: true, Thin: k.font.thin,
		W: uint16(b.w), H: uint16(b.h), Left: float32(b.left), Top: float32(b.top)}
	entry := savedPhase{image: image, scale: scale}
	if k.subX < 6 && c.matchShift(k, &entry, b.pix) {
		c.entries[k] = entry
	} else if len(c.pixels)+len(b.pix) <= cap(c.pixels) {
		entry.offset = uint32(len(c.pixels))
		c.entries[k] = entry
		c.pixels = append(c.pixels, b.pix...)
	}
}

// ClearType can place a glyph at six positions per pixel. Two positions
// apart may just shift coverage one color channel. Use that only as a
// search hint: the new image must match in every byte, including alpha,
// bearings and padding accounted for, whatever the engine or settings.
func (c *phaseCache) matchShift(k glyphKey, e *savedPhase, data []byte) bool {
	var tmp [256 * 4]byte
	for _, d := range [...]int{-2, 2, -4, 4} {
		prev := k
		prev.subX = uint8(int(k.subX) + d)
		if prev.subX >= 6 {
			continue
		}
		ref, ok := c.entries[prev]
		if !ok || ref.sourceW != 0 || ref.scale != e.scale || ref.image.H != e.image.H || ref.image.Top != e.image.Top {
			continue
		}
		shift := 3*int(e.image.Left-ref.image.Left) + d/2
		if shift < -2 || shift > 2 || shift == 0 {
			continue
		}
		row := tmp[:int(e.image.W)*4]
		src, stride := c.pixels[ref.offset:], int(ref.image.W)*4
		match := true
		for y := range int(e.image.H) {
			shiftCoverage(row, src[y*stride:][:stride], shift)
			if !bytes.Equal(row, data[y*len(row):][:len(row)]) {
				match = false
				break
			}
		}
		if match {
			e.offset, e.sourceW, e.shift = ref.offset, ref.image.W, int8(shift)
			return true
		}
	}
	return false
}

// shiftCoverage reconstructs an RGBA row at a displacement of one or two
// channels, with zero coverage beyond the source row. Each alpha is the
// rounded mean of the three reconstructed channels.
func shiftCoverage(dst, src []byte, delta int) {
	if delta < 0 {
		rgb := binary.LittleEndian.Uint32(src) << uint(-delta*8) & 0xffffff
		binary.LittleEndian.PutUint32(dst, uint32(coverageAlpha(uint64(rgb))))
		dst = dst[4:]
		delta += 3
	}
	shift := uint(delta * 8)
	const ones uint64 = 1<<32 | 1
	keep := ones * (0xffffff >> shift)
	moved := ones * ((1 << shift) - 1)
	for len(dst) >= 8 && len(src) >= 12 {
		a, b := binary.LittleEndian.Uint64(src), binary.LittleEndian.Uint64(src[4:])
		rgb := a>>shift&keep | (b&moved)<<(24-shift)
		binary.LittleEndian.PutUint64(dst, coverageAlpha(rgb))
		src, dst = src[8:], dst[8:]
	}
	for len(dst) > 0 {
		var pair uint64
		if len(src) > 0 {
			pair = uint64(binary.LittleEndian.Uint32(src) & 0xffffff)
			src = src[4:]
			if len(src) > 0 {
				pair |= uint64(binary.LittleEndian.Uint32(src)) << 24
			}
		}
		rgb := pair >> shift & 0xffffff
		binary.LittleEndian.PutUint32(dst, uint32(coverageAlpha(rgb)))
		dst = dst[4:]
	}
}

// coverageAlpha fills the alpha bytes of two RGB pixels in 32-bit lanes.
func coverageAlpha(rgb uint64) uint64 {
	const ones uint64 = 1<<32 | 1
	const mask = ones * 255
	sum := (rgb & mask) + (rgb >> 8 & mask) + (rgb >> 16 & mask) + ones
	// For 0..766 this divides by 3 exactly, rounding down:
	// 3*683 = 2049, so the error is less than 1/3 in each lane.
	return rgb | (sum*683>>11&mask)<<24
}
