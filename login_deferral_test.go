package main

import "testing"

func TestPeriodicLoginDeferralDuringNativePlayback(t *testing.T) {
	stream, err := testNativePlaybackStream()
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	n := &nativePlayer{stream: stream}
	b := &browser{player: &playerWindow{native: n}}
	for _, id := range []uint64{1, 2, 3} {
		if _, ok := b.periodicLoginCandidate(id, true); ok {
			t.Fatal("started during playback")
		}
	}
	if b.loginDeferred != 1 {
		t.Fatal("ticks did not coalesce")
	}
	stream.Pause()
	b.nativeOpenQueued = true
	if _, ok := b.periodicLoginCandidate(4, true); ok {
		t.Fatal("queued Play did not block catch-up")
	}
	b.nativeOpenQueued = false
	n.loadingStream = true
	if _, ok := b.periodicLoginCandidate(5, true); ok {
		t.Fatal("loading did not block catch-up")
	}
	n.loadingStream = false
	b.loginBusy = true
	if _, ok := b.periodicLoginCandidate(6, true); ok {
		t.Fatal("existing check did not block catch-up")
	}
	b.loginBusy = false
	if id, ok := b.periodicLoginCandidate(7, true); !ok || id != 1 {
		t.Fatalf("wrong catch-up: %d %v", id, ok)
	}
	stream.Play()
	if b.loginDeferred != 1 || !b.blocksPeriodicLogin() {
		t.Fatal("resume did not guard queued catch-up")
	}
	b.player = nil
	if _, ok := b.periodicLoginCandidate(8, true); !ok {
		t.Fatal("closed player did not release deferral")
	}
	b.closed = true
	if _, ok := b.periodicLoginCandidate(9, true); ok {
		t.Fatal("app close scheduled a check")
	}
}
func TestPeriodicLoginControlLeavesNativePlaybackAlone(t *testing.T) {
	b := &browser{nativeOpenQueued: true}
	if id, ok := b.periodicLoginCandidate(11, false); !ok || id != 11 || b.loginDeferred != 0 {
		t.Fatal("control changed periodic probe")
	}
}
