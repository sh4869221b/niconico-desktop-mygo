package text

import (
	"cmp"
	"encoding/binary"
	"math"
	"math/bits"
	"slices"
)

func strokePad(r float32) int { return int(math.Ceil(float64(r))) + 1 }

type strokeCurve [2][256]byte

// Rounding after a maximum is equivalent to taking the maximum of
// the rounded coverages. Preserve both orders of float32 operations,
// including the final sum minus one. Zero coverage contributes nothing.
func (v *strokeCurve) fill(r, d float32) {
	for c := 1; c < 256; c++ {
		ink := min(r+float32(c)/255-d, 1)
		inverse := min(r+1-float32(255-c)/255-d, 1)
		v[0][c] = byte(max(ink+1-1, 0)*255 + 0.5)
		v[1][255-c] = byte(max(inverse+1-1, 0)*255 + 0.5)
	}
}

// outline returns the coverage of a stroke along the edge of the
// coverage of b, reaching r pixels to each side of it, round at corners:
// what b dilated by r covers and b eroded by r does not. An edge pixel's
// coverage places the edge within it, so that the stroke's edges are as
// smooth as the glyph's. Color glyphs stroke the edge of their alpha.
// scratch is zeroed space for the result and optionally its padded source.
// The atlas copies the result before this storage can be reused.
func (k *strokeKernel) outline(b bitmap, r float32, scratch []byte) bitmap {
	pad := strokePad(r)
	w, h := b.w+2*pad, b.h+2*pad
	// Pad the source once, including the neighborhood of edge pixels.
	// The common mask already holds exactly the coverage bytes we need.
	stride := w + 2*pad
	var smallCov [64 * 64]byte
	cov := smallCov[:]
	if size := stride * (h + 2*pad); size > len(cov) {
		if size+w*h <= len(scratch) {
			cov = scratch[w*h:][:size]
		} else {
			cov = make([]byte, size)
		}
	}
	for y := range b.h {
		row := cov[(y+2*pad)*stride+2*pad:][:b.w]
		if !b.color && !b.subpixel {
			copy(row, b.pix[y*b.w:][:b.w])
			continue
		}
		for x := range row {
			p := b.pix[4*(y*b.w+x):]
			if b.color {
				row[x] = p[3]
			} else {
				row[x] = max(p[0], p[1], p[2])
			}
		}
	}
	k.prepare(r, pad, stride)
	pix := scratch
	if w*h > len(pix) {
		pix = make([]byte, w*h)
	}
	pix = pix[: w*h : w*h]

	result := bitmap{left: b.left - pad, top: b.top - pad, w: w, h: h, pix: pix}
	// Ordinary text fits both the horizontal margin of a word and
	// a small stack buffer. Use running sums for larger images and
	// subpixel radii, where partial centers also need a calculation.
	if r >= 1 && pad <= 16 && h+2*pad <= strokeWordRows {
		k.outlineWords(pix, cov, w, h, pad, stride)
		return result
	}
	core, reach := k.core, r+1
	solid, ring := k.points[:k.saturated], k.points[k.saturated:]
	// Every contributing offset lies in a square of radius pad-1.
	// Track its coverage sum to skip wholly empty and wholly solid
	// neighborhoods, including the large blank areas between strokes.
	// One column sums at most 129 bytes (maximum radius 64).
	var short [256]uint16
	columns := short[:]
	if stride > len(columns) {
		columns = make([]uint16, stride)
	}
	columns = columns[:stride]
	side := 2*pad - 1
	full := 255 * side * side
	var smallInner [256]uint16
	var inner []uint16
	if core > 0 {
		if stride <= len(smallInner) {
			inner = smallInner[:stride]
		} else {
			inner = make([]uint16, stride)
		}
	}
	inset, diameter := pad-1-core, 2*core+1
	innerFull := 255 * diameter * diameter
	// The outer row and column are at least r+1 from the source.
	for y := 1; y < h-1; y++ {
		// Before the first step along each axis the square sees
		// only the zero padding, so both running sums start at zero.
		leaving := cov[y*stride:][:stride]
		entering := cov[(y+side)*stride:][:stride]
		innerLeaving := cov[(y+inset)*stride:][:stride]
		innerEntering := cov[(y+inset+diameter)*stride:][:stride]
		innerSum := 0
		for j := range inner {
			inner[j] += uint16(innerEntering[j]) - uint16(innerLeaving[j])
		}
		for j := range columns {
			columns[j] += uint16(entering[j]) - uint16(leaving[j])
		}
		sum := 0
	pixels:
		for x := 1; x < w-1; x++ {
			sum += int(columns[x+side]) - int(columns[x])
			if inner != nil {
				innerSum += int(inner[x+inset+diameter]) - int(inner[x+inset])
				// Any ink and any gap in the inner square saturate
				// both the dilation and its inverse.
				if innerSum != 0 && innerSum != innerFull {
					pix[y*w+x] = 255
					continue
				}
			}
			if sum == 0 || sum == full {
				continue
			}
			i := (y+pad)*stride + x + pad
			center := cov[i]
			// Every other pixel is at least one unit away, contributing
			// at most r to either dilation. A partly covered center thus
			// determines both maxima. A solid or empty one saturates one
			// side; only the opposite side needs a neighborhood search.
			if center != 0 && center != 255 {
				if r >= 1 {
					pix[y*w+x] = 255
					continue
				}
				c := float32(center) / 255
				v := min(r+c, 1) + min(reach-c, 1) - 1
				if v > 0 {
					pix[y*w+x] = uint8(v*255 + 0.5)
				}
			} else {
				for _, k := range solid {
					a, b := int(k.a), int(k.b)
					if cov[i+a] != center || cov[i-a] != center || cov[i+b] != center || cov[i-b] != center {
						pix[y*w+x] = 255
						continue pixels
					}
				}
				pix[y*w+x] = strokeLevel(ring, cov, i, center)
			}
		}
	}
	return result
}

// Only the ring between r-1 and r+1 needs a coverage lookup.
// At this point the center is either fully covered or empty.
func strokeLevel(ring []strokeOffset, cov []byte, i int, center byte) byte {
	// A full-width accumulator avoids a byte-sized max at each distance.
	var level uint32
	for _, p := range ring {
		if level >= uint32(p.limit) {
			break
		}
		a, b := int(p.a), int(p.b)
		if center == 0 {
			c := max(cov[i+a], cov[i-a], cov[i+b], cov[i-b])
			level = max(level, uint32(p.curve[0][c]))
		} else {
			c := min(cov[i+a], cov[i-a], cov[i+b], cov[i-b])
			level = max(level, uint32(p.curve[1][c]))
		}
	}
	return byte(level)
}

const strokeWordRows = 256

// Each bit is one column. Partial coverage contributes to both masks.
type strokeRow struct{ ink, gap uint64 }

// Gather the high bits of eight nonzero-byte tests into the low byte.
// The addition cannot carry into an adjacent byte.
func coverageBits(v uint64) uint64 {
	const low = uint64(0x7f7f7f7f7f7f7f7f)
	high := ((v & low) + low | v) &^ low
	return (high >> 7) * 0x0102040810204080 >> 56
}

// Grow the horizontal reach of the inner square, doubling the
// covered distance at each step until just the remainder is left.
func spreadStroke(v uint64, radius int) uint64 {
	for step := 1; radius > 0; step *= 2 {
		n := min(step, radius)
		v |= v<<n | v>>n
		radius -= n
	}
	return v
}

// Include the four rotations of each offset, just as in strokeLevel.
func (r *strokeRow) include(rows *[strokeWordRows]strokeRow, y int, points []strokeOffset) {
	for _, o := range points {
		i, j := int(o.x), int(o.y)
		r.ink |= rows[y+j].ink>>i | rows[y-j].ink<<i | rows[y+i].ink<<j | rows[y-i].ink>>j
		r.gap |= rows[y+j].gap>>i | rows[y-j].gap<<i | rows[y+i].gap<<j | rows[y-i].gap>>j
	}
}

// outlineWords processes adjacent columns together, leaving room
// for the full neighborhood on both sides of each group.
func (k *strokeKernel) outlineWords(pix, cov []byte, w, h, pad, stride int) {
	var rows [strokeWordRows]strokeRow
	core, radius := k.core, pad-1
	solid, ring := k.points[:k.saturated], k.points[k.saturated:]
	first := len(ring) / 2
	for x := 1; x < w-1; x += 64 - 2*radius {
		n := min(64-2*radius, w-1-x)
		mask := (uint64(1)<<n - 1) << radius
		for y := 0; y < h+2*pad; y++ {
			if y < 2*pad || y >= h {
				rows[y] = strokeRow{0, ^uint64(0)}
				continue
			}
			var r strokeRow
			// The padded source includes extra rows below the glyph. A
			// final word can extend into them. Its excess bits lie beyond
			// the right margin and cannot contribute to a masked pixel.
			p := cov[y*stride+x+1:]
			for j := 0; j < n+2*radius; j += 8 {
				d := binary.LittleEndian.Uint64(p[j:])
				r.ink |= coverageBits(d) << j
				r.gap |= coverageBits(^d) << j
			}
			rows[y] = r
		}
		for y := 1; y < h-1; y++ {
			at := y + pad
			var r strokeRow
			for q := at - core; q <= at+core; q++ {
				r.ink |= rows[q].ink
				r.gap |= rows[q].gap
			}
			r.ink = spreadStroke(r.ink, core)
			r.gap = spreadStroke(r.gap, core)
			r.include(&rows, at, solid)
			// A mixture inside r-1 saturates both sides of the
			// stroke. A uniform neighborhood out to r+1 is empty.
			covered := r.ink & r.gap & mask
			// The offsets are ordered by distance. For pixels still
			// uniform after the first half, none of those samples
			// can affect the edge. Skip them in strokeLevel.
			r.include(&rows, at, ring[:first])
			near := r.ink & r.gap & mask &^ covered
			r.include(&rows, at, ring[first:])
			edge := r.ink & r.gap & mask &^ covered &^ near
			off := y*w + x - radius
			if covered != 0 {
				span := pix[off+radius:][:n]
				v := covered >> radius
				for len(span) >= 8 && v != 0 {
					binary.LittleEndian.PutUint64(span, strokeBytes(byte(v)))
					span = span[8:]
					v >>= 8
				}
				for v != 0 {
					span[bits.TrailingZeros64(v)] = 255
					v &= v - 1
				}
			}
			for near != 0 {
				j := bits.TrailingZeros64(near)
				near &= near - 1
				i := at*stride + x + 1 + j
				pix[off+j] = strokeLevel(ring, cov, i, cov[i])
			}
			for edge != 0 {
				j := bits.TrailingZeros64(edge)
				edge &= edge - 1
				i := at*stride + x + 1 + j
				pix[off+j] = strokeLevel(ring[first:], cov, i, cov[i])
			}
		}
	}
}

type strokeOffset struct {
	a, b  int32
	x, y  int16
	d     float32
	limit byte
	curve *strokeCurve
}

// The radius determines the neighborhood and coverage. Only the
// byte offsets depend on the current glyph's padded width.
type strokeKernel struct {
	radius                  float32
	core, saturated, stride int
	points                  []strokeOffset
	curves                  []strokeCurve
}

func (k *strokeKernel) prepare(r float32, pad, stride int) {
	if k.radius != r || k.stride == 0 {
		// Inside this square even its corners are at most r-1 away.
		// A running sum can test it as a whole. Omit those offsets
		// from the kernel. Check the rounded distance
		// with the very same calculation as for an individual offset.
		core := int(max(0, r-1) / math.Sqrt2)
		if core > 0 && float32(math.Sqrt(float64(2*core*core))) > r-1 {
			core--
		}

		k.radius, k.core, k.stride = r, core, 0
		// One quadrant enumerates all four rotations of each nonzero
		// offset. They have equal distance, so only their maximum (or
		// minimum for a solid center) can affect the result. The offsets
		// fit in int32 even at the 2048-pixel glyph and 64-pixel radius limits.
		clear(k.points)
		k.points = k.points[:0]
		for dy := 0; dy < pad; dy++ {
			for dx := 1; dx < pad; dx++ {
				if dx <= core && dy <= core {
					continue
				}
				d := float32(math.Sqrt(float64(dx*dx + dy*dy)))
				if d < r+1 {
					k.points = append(k.points, strokeOffset{x: int16(dx), y: int16(dy), d: d})
				}
			}
		}
		slices.SortFunc(k.points, func(a, b strokeOffset) int { return cmp.Compare(a.d, b.d) })
		// A positive sample within r-1 always saturates the stroke. Only
		// distances in the outer ring need coverage tables.
		k.saturated = 0
		for k.saturated < len(k.points) && k.points[k.saturated].d <= r-1 {
			k.saturated++
		}
		ring := k.points[k.saturated:]
		if cap(k.curves) < len(ring) {
			k.curves = make([]strokeCurve, len(ring))
		}
		k.curves = k.curves[:len(ring)]
		for i := range ring {
			p := &ring[i]
			p.curve = &k.curves[i]
			p.curve.fill(r, p.d)
			p.limit = p.curve[0][255]
		}
	}
	if k.stride != stride {
		k.stride = stride
		for i := range k.points {
			p := &k.points[i]
			p.a = int32(int(p.y)*stride + int(p.x))
			p.b = int32(int(p.x)*stride - int(p.y))
		}
	}
}

// Invert coverageBits for eight fully covered or empty columns.
// Spread bit i to byte i and extend each nonzero byte to 255.
func strokeBytes(c byte) uint64 {
	const lane = 0x0101010101010101
	const low = 0x7f7f7f7f7f7f7f7f
	v := uint64(c) * lane & 0x8040201008040201
	return ((((v & low) + low) | v) >> 7 & lane) * 255
}
