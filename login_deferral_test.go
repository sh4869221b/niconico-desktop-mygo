package main

import (
	"testing"
	"time"
)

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
	if id, ok := b.periodicLoginCandidate(7, true); ok {
		t.Fatalf("wrong catch-up: %d %v", id, ok)
	}
	stream.Play()
	if b.loginDeferred != 1 || !b.blocksPeriodicLogin() {
		t.Fatal("resume did not guard queued catch-up")
	}
	b.player = nil
	if _, ok := b.periodicLoginCandidate(8, true); ok {
		t.Fatal("tick bypassed the quiet period")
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

func TestDeferredLoginCallbacks(t *testing.T) {
	for _, scenario := range []string{"resume", "resume then pause", "quality", "replacement", "stable", "shutdown", "explicit already serviced"} {
		t.Run(scenario, func(t *testing.T) {
			stream, err := testNativePlaybackStream()
			if err != nil {
				t.Fatal(err)
			}
			defer stream.Close()
			stream.Pause()
			p := &playerWindow{native: &nativePlayer{stream: stream}}
			b := &browser{player: p, loginDeferred: 1}
			var timers, ui []func()
			after := func(delay time.Duration, run func()) {
				if delay != 500*time.Millisecond || len(timers) != 0 {
					t.Fatal("expected one 500 ms timer")
				}
				timers = append(timers, func() { ui = append(ui, run) })
			}
			starts := 0
			check := func(id uint64) {
				if id != 1 {
					t.Fatalf("wrong pending ID %d", id)
				}
				starts++
				b.loginDeferred = 0
			}
			arm := func() { b.armDeferredLogin(after, check) }
			arm()
			if _, ok := b.periodicLoginCandidate(2, true); ok {
				t.Fatal("tick overtook timer")
			}
			timers[0]()
			timers = nil
			switch scenario {
			case "resume", "resume then pause":
				stream.Play()
				arm()
				if scenario == "resume then pause" {
					stream.Pause()
					arm()
				}
			case "quality":
				b.queueNativeQualitySwitch(func(run func()) { ui = append(ui, run) }, func() { p.native.loadingStream = true }, true)
				if b.nativeQualityQueued == 0 {
					t.Fatal("quality was not reserved synchronously")
				}
			case "replacement":
				b.player = nil
				arm()
				b.nativeOpenQueued = true
				arm()
			case "shutdown":
				b.closed = true
			case "explicit already serviced":
				b.loginDeferred = 0
			}
			for len(ui) != 0 {
				run := ui[0]
				ui = ui[1:]
				run()
			}
			if scenario == "resume then pause" {
				if starts != 0 || len(timers) != 1 || len(ui) != 0 {
					t.Fatal("old timer did not restart the quiet period")
				}
				timers[0]()
				timers = nil
				ui[0]()
			}
			want := 0
			if scenario == "stable" || scenario == "resume then pause" {
				want = 1
			}
			if starts != want || len(timers) != 0 || b.nativeQualityQueued != 0 {
				t.Fatalf("starts=%d want=%d timers=%d quality=%d", starts, want, len(timers), b.nativeQualityQueued)
			}
		})
	}
}
