package main

import (
	"testing"
	"time"
)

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
			b := &browser{player: p, loginDeferred: true}
			var timers, ui []func()
			after := func(delay time.Duration, run func()) {
				if delay != 500*time.Millisecond || len(timers) != 0 {
					t.Fatal("expected one 500 ms timer")
				}
				timers = append(timers, func() { ui = append(ui, run) })
			}
			starts := 0
			check := func() {
				starts++
				b.loginDeferred = false
			}
			arm := func() { b.armDeferredLogin(after, check) }
			arm()
			b.periodicLoginTick()
			if !b.loginDeferred {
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
				b.queueNativeQualitySwitch(func(run func()) { ui = append(ui, run) }, func() { p.native.loadingStream = true })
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
				b.loginDeferred = false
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
