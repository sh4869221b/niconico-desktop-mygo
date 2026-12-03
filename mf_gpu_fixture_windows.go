//go:build amd64 && mygo_mfgpudiag && !mygo_measure58 && !mygo_measure60

package main

import "github.com/egoist/mygo/ui/video"

var mfGPUFixture func(*browser, *playerWindow, *nativePlayer)

func loadMFGPUFixture(b *browser, p *playerWindow, n *nativePlayer) bool {
	if mfGPUFixture == nil {
		return false
	}
	mfGPUFixture(b, p, n)
	return true
}

func mfGPUFixtureBounds() bool { return mfGPUFixture != nil }
func mfGPUFixtureOverlay()     { video.MFGPUOverlay() }
