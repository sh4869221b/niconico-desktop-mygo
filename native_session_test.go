package main

import (
	"testing"
	"time"
)

func TestNativeAttemptLosesOwnershipBeforeClose(t *testing.T) {
	p := &playerWindow{target: home + "watch/sm9"}
	b := &browser{player: p}
	n := &nativePlayer{loadingStream: true}
	cancelled := 0
	n.cancel = func() {
		cancelled++
		if b.ownsNative(p, n) {
			t.Fatal("closing decoder still owns the window")
		}
	}
	p.native = n
	if !b.ownsNative(p, n) {
		t.Fatal("current playback rejected")
	}
	p.stopNative()
	p.stopNative()
	if cancelled != 1 {
		t.Fatalf("closed %d times", cancelled)
	}
	p.native = &nativePlayer{loadingStream: true}
	if b.startNativeDecoder(p, n, 0, nativeOpening{title: "old"}, errSignIn) || !p.native.loadingStream || p.title != "" || cancelled != 1 {
		t.Fatal("a late failure reached the replacement")
	}
	b.closed = true
	if b.ownsNative(p, p.native) {
		t.Fatal("closed app accepted a stream")
	}
}

func TestNativeSessionRestoresBeforeSampling(t *testing.T) {
	stream, err := testNativePlaybackStream()
	if err != nil {
		t.Fatal(err)
	}
	route := routeFor(home + "watch/sm9")
	n := newNativeAttempt(route, 0, false, func() {})
	p := &playerWindow{target: route.target, native: n}
	defer p.stopNative()
	b := &browser{player: p, nativeVolume: 90}
	n.qualityRestore = &nativeQualityState{at: 8 * time.Second, paused: true, muted: true, volume: 0.25}
	n.qualityRestore.apply(n)
	n.recorded = true
	b.prepareNativeDecoder(n, stream)
	if !stream.Paused() || !stream.Muted() || stream.Volume() != 0.25 || n.startTarget != 8*time.Second {
		t.Fatal("startup lost quality-switch state")
	}
	frame := b.sampleNativeFrame(p, n)
	if frame.current != 8*time.Second || frame.stream != stream || frame.duration != stream.Duration() || n.retryAt != frame.current || !n.handoffKnown {
		t.Fatalf("sampled %v, retry=%v known=%t", frame.current, n.retryAt, n.handoffKnown)
	}
}
