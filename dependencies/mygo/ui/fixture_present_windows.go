//go:build mygo_avsync_fixture && (amd64 || arm64)

package ui

import (
	"time"

	"github.com/egoist/mygo/internal/gpu/d3d11"
	"github.com/egoist/mygo/internal/media"
	"github.com/egoist/mygo/internal/scene"
)

var fixtureVideoPresent struct {
	enabled bool
	frame   d3d11.FixturePicture
}

// ObserveFixtureVideoPresent observes only the NV12 video picture when the
// synthetic fixture's scene includes that image and DXGI accepts its Present.
func ObserveFixtureVideoPresent(observe func(at time.Duration, image, version uint64, flash bool, before, after int64)) {
	fixtureVideoPresent.enabled = observe != nil
	fixtureVideoPresent.frame = d3d11.FixturePicture{}
	if observe == nil {
		d3d11.ObserveFixturePresent(nil, nil)
		return
	}
	d3d11.ObserveFixturePresent(func(s *scene.Scene) d3d11.FixturePicture {
		f := fixtureVideoPresent.frame
		for _, op := range s.Ops {
			if op.Image != nil && op.Image.ID() == f.Image && op.Image.Version() == f.Version &&
				op.Rect.W > 0 && op.Rect.H > 0 {
				return f
			}
		}
		return d3d11.FixturePicture{}
	}, func(p d3d11.FixturePicture, before, after int64) {
		observe(p.Position, p.Image, p.Version, p.Flash, before, after)
	})
}

func FixtureVideoQPC() int64 { return d3d11.FixtureQPC() }

func inspectFixturePresent(v *videoEngine, bitmap *Bitmap, pic media.Picture) {
	if !fixtureVideoPresent.enabled {
		return
	}
	s := pic.Surface
	if s == nil || s.Format != scene.SurfaceNV12 || s.Native != 0 || len(s.Planes[0].Pix) == 0 {
		fixtureVideoPresent.frame = d3d11.FixturePicture{}
		return
	}
	fixtureVideoPresent.frame = d3d11.FixturePicture{
		Image: bitmap.img.ID(), Version: bitmap.img.Version(), Position: v.e.Position(),
		Flash: fixtureWhiteLuma(s.Planes[0], pic.W, pic.H),
	}
}

func fixtureWhiteLuma(p scene.Plane, width, height int) bool {
	// The synthetic white flash fills the picture and the backgrounds
	// are dark. Sample the already CPU-backed NV12 plane without copying.
	for _, point := range [][2]int{{1, 1}, {1, 3}, {2, 2}, {3, 1}, {3, 3}} {
		i := (height*point[1]/4)*p.Stride + width*point[0]/4
		if i < 0 || i >= len(p.Pix) || p.Pix[i] < 220 {
			return false
		}
	}
	return true
}
