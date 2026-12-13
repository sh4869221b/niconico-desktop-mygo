package scene

import (
	"bytes"
	"image"
	"slices"
	"testing"
)

func TestAtlasChangesFollowShelves(t *testing.T) {
	a := NewAtlas(1, 256, 256)
	put := func(x, y int) { a.Put(x, y, 3, 2, []byte{1, 2, 3, 4, 5, 6}, 3) }
	check := func(version uint64, want ...image.Rectangle) {
		t.Helper()
		if got, full := a.Changes(a.Generation(), version); full || !slices.Equal(got, want) {
			t.Fatalf("changes since %d: %v full=%v, want %v", version, got, full, want)
		}
	}
	put(0, 0)
	put(0, 4)
	put(4, 0)
	check(0, image.Rect(0, 0, 8, 3), image.Rect(0, 4, 4, 7))
	check(2, image.Rect(4, 0, 8, 3))
	check(3)
	v := a.Version()
	for i := range 40 {
		put(i%20*4, (i/20)*192)
	}
	check(v, image.Rect(0, 0, 80, 3), image.Rect(0, 192, 80, 195))
	v = a.Version()
	for i := range 40 {
		put(i%20*4, (i/20)*3)
	}
	check(v, image.Rect(0, 0, 80, 6))
	// Even when two rows are in the same 1/32 of the atlas, their
	// changes can be far apart horizontally.
	v = a.Version()
	for i := range 40 {
		put(i%20*4+(i/20)*168, 64+(i/20)*4)
	}
	check(v, image.Rect(0, 64, 80, 67), image.Rect(168, 68, 248, 71))
}

func TestAtlasUploadsReconstructEveryPixel(t *testing.T) {
	for _, bpp := range []int{1, 4} {
		a := NewAtlas(bpp, 128, 128)
		uploaded := make([]byte, len(a.Pix))
		for _, count := range []int{0, 1, 4, 32, 33, 112, 250, 128, 1, atlasLog + 1} {
			gen, version := a.Generation(), a.Version()
			for i := range count {
				x, y := i*31%121, i*13%119
				w, h := 1+i%7, 1+i%9
				a.Put(x, y, w, h, bytes.Repeat([]byte{byte(i + count)}, w*h*bpp), w*bpp)
			}
			rects, full := a.Changes(gen, version)
			if full != (count > atlasLog) || len(rects) > 32 {
				t.Fatalf("after %d puts: %d patches, full=%v", count, len(rects), full)
			}
			if full {
				copy(uploaded, a.Pix)
			}
			for _, r := range rects {
				for y := r.Min.Y; y < r.Max.Y; y++ {
					pos, length := (y*a.W+r.Min.X)*bpp, r.Dx()*bpp
					copy(uploaded[pos:][:length], a.Pix[pos:][:length])
				}
			}
			if !bytes.Equal(uploaded, a.Pix) {
				t.Fatalf("lost texels or padding after %d puts at %d B/px", count, bpp)
			}
		}
	}
}

func TestAtlasRepackCopiesEachRectangle(t *testing.T) {
	for _, bpp := range []int{1, 4} {
		a := NewAtlas(bpp, 128, 128)
		var rects []image.Rectangle
		for i := range 48 {
			w, h := 1+i%11, 2+i%10
			x, y, ok := a.Alloc(w, h)
			if !ok {
				t.Fatal("test data did not fit")
			}
			pix := make([]byte, w*h*bpp)
			for j := range pix {
				pix[j] = byte(7*i + j)
			}
			a.Put(x, y, w, h, pix, w*bpp)
			if i%3 != 0 {
				rects = append(rects, image.Rect(x, y, x+w, y+h))
			}
		}
		gen, v, old := a.Generation(), a.Version(), slices.Clone(a.Pix)
		pos, ok := a.Repack(rects)
		if _, full := a.Changes(gen, v); !ok || !full {
			t.Fatal("repacking did not invalidate the old texture")
		}
		want := make([]byte, len(a.Pix))
		for i, r := range rects {
			for y := range r.Dy() {
				src := ((r.Min.Y+y)*a.W + r.Min.X) * bpp
				dst := ((pos[i].Y+y)*a.W + pos[i].X) * bpp
				copy(want[dst:], old[src:][:r.Dx()*bpp])
			}
		}
		if !bytes.Equal(a.Pix, want) {
			t.Fatalf("repacking changed bitmap content or padding at %d B/px", bpp)
		}
	}
}

func TestAtlasGrowForMatchesSequentialDoubling(t *testing.T) {
	for _, bpp := range []int{1, 4} {
		for _, tc := range []struct {
			size  image.Point
			area  int
			force bool
			steps int
		}{
			{image.Pt(16, 32), 512, false, 0},
			{image.Point{}, 0, true, 1},
			{image.Pt(130, 20), 0, false, 4},
			{image.Pt(1, 1), 16000, true, 3},
		} {
			makeAtlas := func() *Atlas {
				a := NewAtlas(bpp, 16, 32)
				pix := bytes.Repeat([]byte{42}, 9*bpp)
				x, y, _ := a.Alloc(3, 3)
				a.Put(x, y, 3, 3, pix, 3*bpp)
				x, y, _ = a.AllocTransient(3, 3)
				a.Put(x, y, 3, 3, pix, 3*bpp)
				return a
			}
			got, want := makeAtlas(), makeAtlas()
			changed := got.GrowFor(tc.area, tc.size, tc.force)
			for range tc.steps {
				want.Grow()
			}
			if changed != (tc.steps > 0) || got.W != want.W || got.H != want.H ||
				got.Generation() != 1+uint64(tc.steps) || got.Version() != 2+uint64(tc.steps) ||
				!bytes.Equal(got.Pix, want.Pix) || !slices.Equal(got.log, want.log) ||
				!slices.Equal(got.shelves, want.shelves) || !slices.Equal(got.transient, want.transient) ||
				got.bottom != want.bottom || got.top != want.top {
				t.Fatalf("%d B/px, %+v: changed texture, shelf or renderer state", bpp, tc)
			}
		}
	}
}
