//go:build (amd64 || arm64) && mygo_frameserver && !mygo_measure58

package main

var frameServerFixture func(*browser, *playerWindow, *nativePlayer)

func loadFrameServerFixture(b *browser, p *playerWindow, n *nativePlayer) bool {
	if frameServerFixture == nil {
		return false
	}
	frameServerFixture(b, p, n)
	return true
}
