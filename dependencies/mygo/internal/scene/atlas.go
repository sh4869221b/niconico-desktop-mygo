package scene

import (
	"cmp"
	"image"
	"slices"
)

// MaxAtlasSize is the largest width and height an Atlas grows to.
const MaxAtlasSize = 4096

// Atlas packs small bitmaps, such as rasterized glyphs, into one larger
// bitmap that renderers keep as a texture. It records which rectangles
// changed so that renderers upload only those. Main thread only.
//
// Lasting bitmaps fill shelves down from the top. Bitmaps a single frame
// draws, such as the masks of animated shapes, fill shelves up from the
// bottom, and ResetTransient frees them all at once, so that they never
// crowd out the lasting ones.
type Atlas struct {
	// BPP is the number of bytes per pixel: 1 for coverage masks, 4 for
	// premultiplied RGBA.
	BPP int
	// W and H are the size in pixels; Pix holds rows of W*BPP bytes.
	W, H int
	Pix  []byte

	gen     uint64
	version uint64
	log     []image.Rectangle
	// Lasting shelves span rows [0, bottom), transient ones [top, H).
	shelves, transient []shelf
	bottom, top        int
}

type shelf struct{ y, h, x int }

// atlasLog is how many changes an atlas remembers; a renderer further
// behind uploads the whole atlas.
const atlasLog = 512

// NewAtlas returns an empty w×h atlas of bpp bytes per pixel.
func NewAtlas(bpp, w, h int) *Atlas {
	return &Atlas{BPP: bpp, W: w, H: h, Pix: make([]byte, w*h*bpp), gen: 1, top: h}
}

// Generation changes when the atlas is resized, reset or repacked, which
// makes renderers create a new texture and upload all of it.
func (a *Atlas) Generation() uint64 { return a.gen }

// Version increases with every change.
func (a *Atlas) Version() uint64 { return a.version }

// Changes returns the rectangles changed since version, or full when the
// renderer, which last uploaded version of generation gen, must upload
// everything.
func (a *Atlas) Changes(gen, version uint64) (rects []image.Rectangle, full bool) {
	if gen != a.gen {
		return nil, true
	}
	if version >= a.version {
		return nil, false
	}
	// Puts increment the version once. A generation change clears the log,
	// so only this suffix can still describe the texture the renderer has.
	n := a.version - version
	if n > uint64(len(a.log)) {
		return nil, true
	}
	recent := a.log[len(a.log)-int(n):]
	if len(recent) > 32 {
		return a.uploadBands(recent), false
	}
	// Consecutive allocations on one shelf touch at the padding pixel.
	// Join only exact horizontal neighbors. No extra pixels are uploaded.
	rects = make([]image.Rectangle, 0, len(recent))
next:
	for _, r := range recent {
		for i := range rects {
			prev := &rects[i]
			if prev.Max.X == r.Min.X && prev.Min.Y == r.Min.Y && prev.Max.Y == r.Max.Y {
				prev.Max.X = r.Max.X
				continue next
			}
		}
		rects = append(rects, r)
	}
	return rects, false
}

// For a burst of changes, split the dirty rectangle only when the
// bytes saved justify the additional upload calls.
func (a *Atlas) uploadBands(recent []image.Rectangle) []image.Rectangle {
	var union image.Rectangle
	for _, r := range recent {
		union = union.Union(r)
	}
	// A few shelves may occupy only a small part of the texture.
	// Partition the dirty height, leaving each bitmap intact.
	var bands [48]image.Rectangle
	for _, r := range recent {
		if r.Empty() {
			continue
		}
		i := (r.Min.Y - union.Min.Y) * len(bands) / union.Dy()
		bands[i] = bands[i].Union(r)
	}
	area, n := 0, 0
	for _, r := range bands {
		if !r.Empty() {
			area += r.Dx() * r.Dy()
			n++
		}
	}
	const bytesPerCall = 32 << 10
	if n <= 1 || (union.Dx()*union.Dy()-area)*a.BPP <= (n-1)*bytesPerCall {
		return []image.Rectangle{union}
	}
	result := make([]image.Rectangle, 0, n)
	for _, r := range bands {
		if !r.Empty() {
			result = append(result, r)
		}
	}
	return result
}

// Alloc reserves a lasting w×h rectangle, keeping a pixel of padding to its
// right and below it so that filtering never reads a neighbor. It reports
// false when the atlas is full; the caller then repacks, grows or resets
// it.
func (a *Atlas) Alloc(w, h int) (x, y int, ok bool) {
	return a.alloc(&a.shelves, false, w, h)
}

// AllocTransient is Alloc for a rectangle needed until ResetTransient.
func (a *Atlas) AllocTransient(w, h int) (x, y int, ok bool) {
	return a.alloc(&a.transient, true, w, h)
}

func (a *Atlas) alloc(shelves *[]shelf, up bool, w, h int) (x, y int, ok bool) {
	pw, ph := w+1, h+1
	if pw > a.W || ph > a.H {
		return 0, 0, false
	}
	best := -1
	for i, s := range *shelves {
		if s.h >= ph && s.h <= ph+ph/4+2 && a.W-s.x >= pw && (best < 0 || s.h < (*shelves)[best].h) {
			best = i
		}
	}
	if best < 0 {
		if a.bottom+ph > a.top {
			return 0, 0, false
		}
		// A shelf a little taller than its first bitmap takes the next
		// ones, which are often a little taller (larger text, shapes).
		step := max(4, ph/8)
		sh := min((ph+step-1)/step*step, a.top-a.bottom)
		y := a.bottom
		if up {
			a.top -= sh
			y = a.top
		} else {
			a.bottom += sh
		}
		*shelves = append(*shelves, shelf{y: y, h: sh})
		best = len(*shelves) - 1
	}
	s := &(*shelves)[best]
	x, y = s.x, s.y
	s.x += pw
	return x, y, true
}

// ResetTransient frees the rectangles AllocTransient reserved.
func (a *Atlas) ResetTransient() {
	a.transient = a.transient[:0]
	a.top = a.H
}

// Put copies a w×h bitmap with rows of stride bytes to (x, y), and clears
// the padding after it, which may hold an earlier bitmap's pixels.
func (a *Atlas) Put(x, y, w, h int, src []byte, stride int) {
	bpp := a.BPP
	row := w * bpp
	for j := 0; j < h; j++ {
		i := ((y+j)*a.W + x) * bpp
		copy(a.Pix[i:][:row], src[j*stride:][:row])
		if x+w < a.W {
			clear(a.Pix[i+row:][:bpp])
		}
	}
	r := image.Rect(x, y, min(x+w+1, a.W), min(y+h+1, a.H))
	if y+h < a.H {
		i := ((y+h)*a.W + x) * bpp
		clear(a.Pix[i:][:r.Dx()*bpp])
	}
	a.version++
	a.log = append(a.log, r)
	if len(a.log) > atlasLog {
		// A dense single frame can contain over 300 puts. Keep enough
		// recent changes through a trim to avoid a full texture reload.
		a.log = append(a.log[:0], a.log[len(a.log)-atlasLog*3/4:]...)
	}
}

// Grow doubles the atlas up to MaxAtlasSize, keeping its lasting bitmaps
// where they are; it frees the transient ones. It reports false when the
// atlas is already at its largest.
func (a *Atlas) Grow() bool {
	return a.GrowFor(0, image.Point{}, true)
}

// GrowFor has the same result as successive calls to Grow until the
// dimensions and area fit. With force, grow at least once if possible.
// Count every step for renderers, but allocate only the final pixels.
func (a *Atlas) GrowFor(area int, size image.Point, force bool) bool {
	w, h := a.W, a.H
	for w > 0 && h > 0 && (force || area > w*h || size.X > w || size.Y > h) && (w < MaxAtlasSize || h < MaxAtlasSize) {
		w, h = min(w*2, MaxAtlasSize), min(h*2, MaxAtlasSize)
		a.changedAll()
		force = false
	}
	if w == a.W && h == a.H {
		return false
	}
	pix := make([]byte, w*h*a.BPP)
	for j := 0; j < a.bottom; j++ {
		copy(pix[j*w*a.BPP:], a.Pix[j*a.W*a.BPP:(j+1)*a.W*a.BPP])
	}
	a.W, a.H, a.Pix = w, h, pix
	a.ResetTransient()
	return true
}

// Repack frees the atlas and allocates rects, lasting rectangles of it,
// again, tallest first, moving their pixels along. It returns where each
// went, or false, changing nothing, when they do not fit.
func (a *Atlas) Repack(rects []image.Rectangle) ([]image.Point, bool) {
	order := make([]int, len(rects))
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(i, j int) int {
		return cmp.Or(cmp.Compare(rects[j].Dy(), rects[i].Dy()), cmp.Compare(rects[j].Dx(), rects[i].Dx()))
	})
	plan := Atlas{W: a.W, H: a.H, top: a.H}
	pos := make([]image.Point, len(rects))
	for _, i := range order {
		x, y, ok := plan.Alloc(rects[i].Dx(), rects[i].Dy())
		if !ok {
			return nil, false
		}
		pos[i] = image.Pt(x, y)
	}
	// A dense frame can retain thousands of glyphs. Use free rows as
	// scratch when possible. Otherwise, keep one contiguous copy.
	size := 0
	for _, r := range rects {
		size += r.Dx() * r.Dy() * a.BPP
	}
	if !a.compactRows(rects, order, pos, plan.bottom, size) {
		saved := make([]byte, 0, size)
		for _, r := range rects {
			row := r.Dx() * a.BPP
			for j := 0; j < r.Dy(); j++ {
				src := ((r.Min.Y+j)*a.W + r.Min.X) * a.BPP
				saved = append(saved, a.Pix[src:][:row]...)
			}
		}
		clear(a.Pix)
		for i, r := range rects {
			row := r.Dx() * a.BPP
			for j := 0; j < r.Dy(); j++ {
				dst := ((pos[i].Y+j)*a.W + pos[i].X) * a.BPP
				copy(a.Pix[dst:][:row], saved[:row])
				saved = saved[row:]
			}
		}
	}
	a.shelves, a.bottom = plan.shelves, plan.bottom
	a.ResetTransient()
	a.changedAll()
	return pos, true
}

// Try to use the bottom of this atlas as scratch. Each source shelf
// is traversed from bottom right, so compaction into the tail cannot
// overwrite pixels that have yet to be read. A second traversal uses
// the same order to restore the rows at their new positions.
func (a *Atlas) compactRows(rects []image.Rectangle, order []int, pos []image.Point, bottom, size int) bool {
	cut := len(a.Pix) - size
	if cut < bottom*a.W*a.BPP {
		return false
	}
	slices.SortFunc(order, func(i, j int) int {
		x, y := rects[i], rects[j]
		return cmp.Or(cmp.Compare(y.Min.Y, x.Min.Y), cmp.Compare(y.Min.X, x.Min.X))
	})
	// Require nonoverlapping shelves. Fall back to a separate copy
	// when the caller is repacking arbitrary subrectangles.
	right, bottomEdge, shelfY := a.W, a.H, a.H
	for _, i := range order {
		r := rects[i]
		if r.Min.Y != shelfY {
			right, bottomEdge, shelfY = a.W, shelfY, r.Min.Y
		}
		if r.Max.X > right || r.Max.Y > bottomEdge {
			return false
		}
		right = r.Min.X
	}
	for pass := range 2 {
		if pass == 1 {
			clear(a.Pix[:cut])
		}
		// Each shelf consists of rectangles with equal top edges, but
		// their heights can differ. Walk physical rows, not whole glyphs.
		tail := len(a.Pix)
		for i := 0; i < len(order); {
			first, h, y := i, 0, rects[order[i]].Min.Y
			for i < len(order) && rects[order[i]].Min.Y == y {
				h = max(h, rects[order[i]].Dy())
				i++
			}
			for row := h - 1; row >= 0; row-- {
				for _, k := range order[first:i] {
					r := rects[k]
					if row >= r.Dy() {
						continue
					}
					width := r.Dx() * a.BPP
					tail -= width
					if pass == 0 {
						src := ((r.Min.Y+row)*a.W + r.Min.X) * a.BPP
						copy(a.Pix[tail:][:width], a.Pix[src:])
					} else {
						dst := ((pos[k].Y+row)*a.W + pos[k].X) * a.BPP
						copy(a.Pix[dst:][:width], a.Pix[tail:])
					}
				}
			}
		}
	}
	clear(a.Pix[cut:])
	return true
}

// Reset empties the atlas: every allocation becomes invalid.
func (a *Atlas) Reset() {
	clear(a.Pix)
	a.shelves = a.shelves[:0]
	a.bottom = 0
	a.ResetTransient()
	a.changedAll()
}

// changedAll makes renderers upload the whole atlas.
func (a *Atlas) changedAll() {
	a.gen++
	a.version++
	a.log = a.log[:0]
}
