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
		b.w <= 0 || b.h <= 0 || b.w > 256 || b.h > 256 || len(b.pix) != 4*b.w*b.h || len(c.entries) >= phaseEntries {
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
		return
	}
	// Subpixel images normally store their mean coverage as alpha.
	// Keep the RGB triples alone if the alpha bytes all agree. On
	// failure render as usual without remembering an inexact image.
	stride := packedStride(b.w)
	size := stride * b.h
	if len(c.pixels)+size > cap(c.pixels) {
		return
	}
	entry.offset = uint32(len(c.pixels))
	space := c.pixels[:len(c.pixels)+size]
	dst := space[entry.offset:]
	for y := range b.h {
		if !packCoverage(dst[y*stride:][:stride], b.pix[4*y*b.w:][:4*b.w]) {
			return
		}
	}
	entry.sourceW = uint16(b.w)
	c.pixels = space
	c.entries[k] = entry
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
		if !ok || ref.shift != 0 || ref.sourceW == 0 || e.image.W > ref.sourceW+1 ||
			ref.scale != e.scale || ref.image.H != e.image.H || ref.image.Top != e.image.Top {
			continue
		}
		shift := 3*int(e.image.Left-ref.image.Left) + d/2
		if shift < -2 || shift > 2 || shift == 0 {
			continue
		}
		row := tmp[:int(e.image.W)*4]
		src, stride := c.pixels[ref.offset:], packedStride(int(ref.sourceW))
		match := true
		for y := range int(e.image.H) {
			unpackCoverage(row, src[y*stride:][:stride], shift)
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

// Leave two transparent channels on the left. The right margin must
// cover a two-channel shift, one additional output pixel, and the last
// pair's two-byte overread (seven bytes in total).
func packedStride(w int) int { return 2 + 3*w + 8 }

func packCoverage(dst, src []byte) bool {
	clear(dst[:2])
	clear(dst[len(dst)-8:])
	dst = dst[2:]
	for len(src) >= 8 {
		pair := binary.LittleEndian.Uint64(src)
		rgb := pair & 0x00ffffff00ffffff
		if pair != coverageAlpha(rgb) {
			return false
		}
		binary.LittleEndian.PutUint64(dst, rgb&0xffffff|rgb>>8&0xffffff000000)
		src, dst = src[8:], dst[6:]
	}
	if len(src) > 0 {
		one := binary.LittleEndian.Uint32(src)
		if one != uint32(coverageAlpha(uint64(one&0xffffff))) {
			return false
		}
		binary.LittleEndian.PutUint32(dst, one&0xffffff)
	}
	return true
}

// Expand into a row up to one pixel wider, shifted by at most two channels.
func unpackCoverage(dst, src []byte, shift int) {
	src = src[2+shift:]
	for len(dst) >= 8 {
		pair := binary.LittleEndian.Uint64(src)
		rgb := pair&0xffffff | (pair>>24&0xffffff)<<32
		binary.LittleEndian.PutUint64(dst, coverageAlpha(rgb))
		src, dst = src[6:], dst[8:]
	}
	if len(dst) > 0 {
		one := binary.LittleEndian.Uint32(src) & 0xffffff
		binary.LittleEndian.PutUint32(dst, uint32(coverageAlpha(uint64(one))))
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
