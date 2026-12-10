//go:build mygo_avsync_fixture

package ui

import (
	"time"

	"github.com/egoist/mygo/internal/media"
	"github.com/egoist/mygo/internal/scene"
)

// These hooks are selected only in the isolated synthetic Windows fixture.
// All state belongs to the UI thread. It is never installed by the app.
var avFixture struct {
	observe    func(time.Duration, time.Duration)
	image      *scene.Image
	at, cost   time.Duration
	pixels     []byte
	lastSecond int64
}

func SetFixtureAVObserver(observe func(position, classifyTime time.Duration)) {
	avFixture.observe, avFixture.image, avFixture.pixels = observe, nil, nil
	avFixture.lastSecond = -1
}

func inspectFixtureAVFrame(v *videoEngine, pic media.Picture, img *scene.Image) {
	if avFixture.observe == nil {
		return
	}
	avFixture.image = nil
	at := v.e.Position()
	ms := at.Milliseconds()
	second := (ms + 100) / 1000
	// Allow an early sampled position around the synthetic one-second
	// flashes. Read back sparse candidates only, using one reusable buffer.
	if gap := ms - second*1000; gap < -90 || gap > 180 || second == avFixture.lastSecond || pic.RGBA == nil {
		return
	}
	start := time.Now()
	avFixture.pixels = pic.RGBA(avFixture.pixels)
	if pic.W <= 0 || pic.H <= 0 || len(avFixture.pixels)/4 < pic.W*pic.H {
		return
	}
	for _, points := range [][2]int{{1, 1}, {1, 3}, {2, 2}, {3, 1}, {3, 3}} {
		i := ((pic.H*points[1]/4)*pic.W + pic.W*points[0]/4) * 4
		rgb := avFixture.pixels[i : i+3]
		if min(rgb[0], rgb[1], rgb[2]) < 220 || max(rgb[0], rgb[1], rgb[2])-min(rgb[0], rgb[1], rgb[2]) > 24 {
			return
		}
	}
	avFixture.image, avFixture.at, avFixture.cost = img, at, time.Since(start)
}

func submitFixtureAVFrame(s *scene.Scene) {
	if avFixture.image == nil {
		return
	}
	for _, op := range s.Ops {
		if op.Image == avFixture.image && op.Rect.W > 0 && op.Rect.H > 0 {
			avFixture.lastSecond = (avFixture.at.Milliseconds() + 100) / 1000
			avFixture.image = nil
			avFixture.observe(avFixture.at, avFixture.cost)
			return
		}
	}
}
