package text

import "math"

// strokeBitmap returns the coverage of a stroke along the edge of the
// coverage of b, reaching r pixels to each side of it, round at corners:
// what b dilated by r covers and b eroded by r does not. An edge pixel's
// coverage places the edge within it, so that the stroke's edges are as
// smooth as the glyph's. Color glyphs stroke the edge of their alpha.
func strokeBitmap(b bitmap, r float32) bitmap {
	pad := int(math.Ceil(float64(r))) + 1
	w, h := b.w+2*pad, b.h+2*pad
	// Pad the source once, including the neighborhood of edge pixels.
	// The common mask already holds exactly the coverage bytes we need.
	stride := w + 2*pad
	cov := make([]byte, stride*(h+2*pad))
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
	// The pixels a pixel's coverage reaches: within r of its edge, which
	// is up to a pixel from its center.
	type offset struct {
		step int
		d    float32
	}
	// Nearest first, as the coverage of a pixel saturates soonest: by
	// their squared distances, counted.
	reach := r + 1
	maxSq := 2 * pad * pad
	counts := make([]int, maxSq+2)
	for dy := -pad; dy <= pad; dy++ {
		for dx := -pad; dx <= pad; dx++ {
			counts[dx*dx+dy*dy+1]++
		}
	}
	for i := 1; i < len(counts); i++ {
		counts[i] += counts[i-1]
	}
	kernel := make([]offset, counts[len(counts)-1])
	for dy := -pad; dy <= pad; dy++ {
		for dx := -pad; dx <= pad; dx++ {
			sq := dx*dx + dy*dy
			kernel[counts[sq]] = offset{dy*stride + dx, float32(math.Sqrt(float64(sq)))}
			counts[sq]++
		}
	}
	for len(kernel) > 0 && kernel[len(kernel)-1].d >= reach {
		kernel = kernel[:len(kernel)-1]
	}
	pix := make([]byte, w*h)
	for y := range h {
		for x := range w {
			i := (y+pad)*stride + x + pad
			center := cov[i]
			// Every other pixel is at least one unit away, contributing
			// at most r to either dilation. A partly covered center thus
			// determines both maxima. A solid or empty one saturates one
			// side; only the opposite side needs a neighborhood search.
			var v float32
			if center != 0 && center != 255 {
				c := float32(center) / 255
				v = min(r+c, 1) + min(reach-c, 1) - 1
			} else {
				for _, k := range kernel[1:] {
					if v >= reach-k.d {
						break
					}
					a := cov[i+k.step]
					if a == center {
						continue
					}
					c := float32(a) / 255
					if center == 0 {
						v = max(v, r+c-k.d)
					} else {
						v = max(v, reach-c-k.d)
					}
					if v >= 1 {
						v = 1
						break
					}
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
