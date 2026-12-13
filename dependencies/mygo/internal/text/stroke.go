package text

import "math"

func strokePad(r float32) int { return int(math.Ceil(float64(r))) + 1 }

// strokeBitmap returns the coverage of a stroke along the edge of the
// coverage of b, reaching r pixels to each side of it, round at corners:
// what b dilated by r covers and b eroded by r does not. An edge pixel's
// coverage places the edge within it, so that the stroke's edges are as
// smooth as the glyph's. Color glyphs stroke the edge of their alpha.
func strokeBitmap(b bitmap, r float32) bitmap { return strokeInto(b, r, nil) }

// scratch is zeroed space for the result and optionally its padded source.
// The atlas copies the result before this storage can be reused.
func strokeInto(b bitmap, r float32, scratch []byte) bitmap {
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
	// One quadrant enumerates all four rotations of each nonzero
	// offset. They have equal distance, so only their maximum (or
	// minimum for a solid center) can affect the result. The offsets
	// fit in int32 even at the 2048-pixel glyph and 64-pixel radius limits.
	type offset struct {
		a, b     int32
		d, limit float32
	}
	// Inside this square even its corners are at most r-1 away.
	// A running sum can test it as a whole, so omit its offsets from
	// both passes that build the kernel. Check the rounded distance
	// with the very same calculation as for an individual offset.
	core := int(max(0, r-1) / math.Sqrt2)
	if core > 0 && float32(math.Sqrt(float64(2*core*core))) > r-1 {
		core--
	}
	firstX := func(dy int) int {
		if dy <= core {
			return core + 1
		}
		return 1
	}
	// Nearest first, as the coverage of a pixel saturates soonest: by
	// their squared distances, counted.
	reach := r + 1
	maxSq := 2 * pad * pad
	const smallPad = 6
	var smallCounts [2*smallPad*smallPad + 2]int
	counts := smallCounts[:]
	if maxSq+2 > len(counts) {
		counts = make([]int, maxSq+2)
	}
	counts = counts[:maxSq+2]
	for dy := 0; dy <= pad; dy++ {
		for dx := firstX(dy); dx <= pad; dx++ {
			counts[dx*dx+dy*dy+1]++
		}
	}
	for i := 1; i < len(counts); i++ {
		counts[i] += counts[i-1]
	}
	var smallKernel [smallPad * (smallPad + 1)]offset
	n := counts[len(counts)-1]
	kernel := smallKernel[:]
	if n > len(kernel) {
		kernel = make([]offset, n)
	}
	kernel = kernel[:n]
	for dy := 0; dy <= pad; dy++ {
		for dx := firstX(dy); dx <= pad; dx++ {
			sq := dx*dx + dy*dy
			// No offset this far or farther can contribute more than limit.
			d := float32(math.Sqrt(float64(sq)))
			kernel[counts[sq]] = offset{int32(dy*stride + dx), int32(dx*stride - dy), d, min(1, reach-d)}
			counts[sq]++
		}
	}
	for len(kernel) > 0 && kernel[len(kernel)-1].d >= reach {
		kernel = kernel[:len(kernel)-1]
	}
	// Within r-1 even the smallest positive coverage saturates the
	// stroke. Only the outer ring needs a floating-point calculation.
	sat := 0
	for sat < len(kernel) && kernel[sat].d <= r-1 {
		sat++
	}
	solid, ring := kernel[:sat], kernel[sat:]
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
	pix := scratch
	if w*h > len(pix) {
		pix = make([]byte, w*h)
	}
	pix = pix[: w*h : w*h]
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
			var v float32
			if center != 0 && center != 255 {
				if r >= 1 {
					pix[y*w+x] = 255
					continue
				}
				c := float32(center) / 255
				v = min(r+c, 1) + min(reach-c, 1) - 1
			} else {
				for _, k := range solid {
					a, b := int(k.a), int(k.b)
					if cov[i+a] != center || cov[i-a] != center || cov[i+b] != center || cov[i-b] != center {
						pix[y*w+x] = 255
						continue pixels
					}
				}
				for _, k := range ring {
					if v >= k.limit {
						break
					}
					a, b := int(k.a), int(k.b)
					if center == 0 {
						c := max(cov[i+a], cov[i-a], cov[i+b], cov[i-b])
						if c != 0 {
							v = max(v, r+float32(c)/255-k.d)
						}
					} else {
						c := min(cov[i+a], cov[i-a], cov[i+b], cov[i-b])
						if c != 255 {
							v = max(v, reach-float32(c)/255-k.d)
						}
					}
				}
				if v >= 1 {
					pix[y*w+x] = 255
					continue
				}
				// Preserve the rounding of the original sum minus one.
				v = v + 1 - 1
			}
			if v > 0 {
				pix[y*w+x] = uint8(v*255 + 0.5)
			}
		}
	}
	return bitmap{left: b.left - pad, top: b.top - pad, w: w, h: h, pix: pix}
}
