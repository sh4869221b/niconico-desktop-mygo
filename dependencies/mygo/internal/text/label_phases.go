package text

import "github.com/egoist/mygo/internal/scene"

// Keep the bitmap caches out of applications that draw no labels.
// Only EnableGlyphHints links their implementation.
type labelBitmaps interface {
	expire(frame uint64)
	strokeSpace(n int) []byte
	save(*System, *scene.Atlas, bool)
	restore(*System, glyphKey, float32) (GlyphImage, bool)
	bitmap(*System, glyphKey, float32, float32) bitmap
	keep(glyphKey, float32, bitmap)
}

type labelCache struct {
	mask, color phaseCache
	stroke      []byte
	retry       map[retryKey]bitmap
	retryPixels []byte
	retryFrame  uint64
	retryBytes  int
}

// The atlas key rounds scales to 1/256. Once evicted, a glyph would
// be rasterized at the actual scale, which may now differ slightly.
type retryKey struct {
	glyph glyphKey
	scale float32
}

// A moving glyph cycles through several fractional positions. Keep the
// bitmaps recently evicted by one atlas repack so that cycling back does
// not require another system font call or another outline. A cache hit
// still allocates in the usual order and uses the normal full-atlas retry.
type phaseCache struct {
	frame   uint64
	entries map[glyphKey]savedPhase
	pixels  []byte
	burst   bool
}

type savedPhase struct {
	image   GlyphImage
	scale   float32
	offset  uint32
	sourceW uint16 // nonzero for a packed RGB image, possibly shifted
	shift   int8
}

const phaseBytes = 4 << 20

func (h *labelCache) expire(frame uint64) {
	if h.retryBytes != 0 {
		clear(h.retry)
		h.retryBytes = 0
		h.retryPixels = h.retryPixels[:0]
		h.retryFrame = frame
	} else if frame-h.retryFrame > 8 {
		h.retryPixels = nil
		h.retry = nil
	}
	if h.mask.entries != nil && frame-h.mask.frame > 8 {
		h.mask = phaseCache{}
	}
	if (h.color.burst || h.color.entries != nil) && frame-h.color.frame > 8 {
		h.color = phaseCache{}
	}
}

// Larger outlines need two working images. The atlas copies the finished
// stroke while the text system is locked, so only one pair is live.
func (h *labelCache) strokeSpace(n int) []byte {
	if n > 256<<10 {
		return nil
	}
	if cap(h.stroke) < n {
		h.stroke = make([]byte, n)
	} else {
		clear(h.stroke[:n])
	}
	return h.stroke[:n]
}

func (h *labelCache) save(s *System, a *scene.Atlas, color bool) {
	clear(s.glyphHints[:])
	c := &h.mask
	if color {
		c = &h.color
	}
	recent := func(key glyphKey, e *atlasEntry) bool {
		return e.OK && e.used != s.frame && s.frame-e.used <= 4 && (color && e.Subpixel || !color && key.stroke != 0)
	}
	total, n, outlined := 0, 0, false
	for k, e := range s.glyphs {
		if e.used == s.frame && k.stroke != 0 && e.OK && (!color || k.subpixel) {
			outlined = true
		}
		if recent(k, e) {
			total += int(e.W) * int(e.H) * a.BPP
			n++
		}
	}
	// Avoid keeping cold glyphs, duplicating large textures or adding
	// work to windows that are no longer drawing outlined text.
	if !outlined || n == 0 || n > 4096 || total*8 < len(a.Pix) {
		*c = phaseCache{}
		return
	}
	if total > phaseBytes {
		// On repeated overflow retain a bounded sample of new subpixel
		// images instead of copying the whole set on every repack.
		if !color || !c.burst || s.frame-c.frame > 8 {
			*c = phaseCache{frame: s.frame, burst: color}
			return
		}
		c.frame = s.frame
		if c.entries == nil {
			c.entries = make(map[glyphKey]savedPhase, 512)
			c.pixels = make([]byte, 0, phaseBytes)
		}
		return
	}
	c.burst = false
	c.frame = s.frame
	if cap(c.pixels) < total {
		c.pixels = make([]byte, 0, min(phaseBytes, total+total/4))
	}
	c.pixels = c.pixels[:0]
	if c.entries == nil {
		c.entries = make(map[glyphKey]savedPhase, n)
	} else {
		clear(c.entries)
	}
	for k, e := range s.glyphs {
		if !recent(k, e) {
			continue
		}
		c.entries[k] = savedPhase{image: e.GlyphImage, scale: e.scale, offset: uint32(len(c.pixels))}
		row := int(e.W) * a.BPP
		for y := 0; y < int(e.H); y++ {
			pos := ((int(e.Y)+y)*a.W + int(e.X)) * a.BPP
			c.pixels = append(c.pixels, a.Pix[pos:][:row]...)
		}
	}
}

func (h *labelCache) restore(s *System, k glyphKey, scale float32) (GlyphImage, bool) {
	if k.stroke == 0 && !k.subpixel {
		return GlyphImage{}, false
	}
	color := k.stroke == 0
	c, a := &h.mask, s.MaskAtlas
	if color {
		c, a = &h.color, s.ColorAtlas
	}
	old, ok := c.entries[k]
	if !ok || old.scale != scale {
		return GlyphImage{}, false
	}
	g := old.image
	x, y, fit := s.alloc(color, int(g.W), int(g.H))
	if !fit {
		return GlyphImage{}, true
	}
	pixels := c.pixels[old.offset:]
	if old.sourceW != 0 {
		// Share the existing scratch. The atlas copies every row while
		// the text system holds its lock. No shifted image exceeds 256 KiB.
		size := int(g.W) * int(g.H) * 4
		if cap(h.stroke) < size {
			h.stroke = make([]byte, size)
		}
		dst := h.stroke[:size]
		row, stride := int(g.W)*4, packedStride(int(old.sourceW))
		for i := range int(g.H) {
			unpackCoverage(dst[i*row:][:row], pixels[i*stride:][:stride], int(old.shift))
		}
		pixels = dst
	}
	a.Put(x, y, int(g.W), int(g.H), pixels, int(g.W)*a.BPP)
	g.X, g.Y = uint16(x), uint16(y)
	return g, true
}

func (h *labelCache) bitmap(s *System, key glyphKey, scale, dx float32) bitmap {
	if h.retryBytes > 0 {
		if b, ok := h.retry[retryKey{key, scale}]; ok {
			return b
		}
	}
	b := s.engine().glyph(key.font, key.id, scale, dx, key.shade, key.subpixel && key.stroke == 0)
	if h.color.burst && h.color.entries != nil && b.subpixel {
		h.color.record(key, scale, b)
	}
	return b
}

// A full atlas will retry this frame. Keep only the failed images and
// copy them because a font engine can reuse its scratch for the next one.
func (h *labelCache) keep(key glyphKey, scale float32, b bitmap) {
	const limit = 4 << 20
	if len(h.retry) >= 2048 || len(b.pix)+h.retryBytes > limit {
		return
	}
	k := retryKey{key, scale}
	if _, ok := h.retry[k]; ok {
		return
	}
	if h.retry == nil {
		h.retry = make(map[retryKey]bitmap)
	}
	// Keep the previous slices valid until BeginFrame. When growing, the
	// old images already have their own references and need no copying.
	if cap(h.retryPixels)-len(h.retryPixels) < len(b.pix) {
		n := min(limit, max(64<<10, len(b.pix), 2*cap(h.retryPixels)))
		h.retryPixels = make([]byte, 0, n)
	}
	start := len(h.retryPixels)
	h.retryPixels = append(h.retryPixels, b.pix...)
	b.pix = h.retryPixels[start:len(h.retryPixels):len(h.retryPixels)]
	h.retry[k] = b
	h.retryBytes += len(b.pix)
}
