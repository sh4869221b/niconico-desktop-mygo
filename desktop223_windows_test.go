package main

import (
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui/video"
	"os"
	"runtime"
	"testing"
	"time"
)

func TestDesktop223Resume(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if runtime.GOARCH != os.Getenv("GOARCH") {
		t.Fatal(runtime.GOARCH)
	}
	stream, err := video.Open(os.Getenv("MP4"))
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	n := &nativePlayer{stream: stream, recorded: true}
	view := ui.NewTester(func(c *ui.Context) { ui.Video(c, stream).Fill() }, 64, 48)
	limit := time.Now().Add(25 * time.Second)
	tick := func() {
		time.Sleep(12 * time.Millisecond)
		view.Frame()
		if err := stream.Err(); err != nil {
			t.Fatal(err)
		}
		if time.Now().After(limit) {
			t.Fatalf("stalled at %v", stream.Position())
		}
	}
	for !stream.Ready() || stream.Position() < 80*time.Millisecond {
		tick()
	}
	if view.Image().RGBAAt(32, 24).R < 180 {
		t.Fatal("expected red before 2x")
	}
	n.setPlaybackRate(2)
	if n.currentPlaybackRate() != 2 {
		t.Fatal(n.playbackRateNotice)
	}
	for stream.Position() < 400*time.Millisecond {
		tick()
	}
	n.togglePlayback()
	for start := time.Now(); time.Since(start) < 150*time.Millisecond; {
		tick()
	}
	held := stream.Position()
	for start := time.Now(); time.Since(start) < 350*time.Millisecond; {
		tick()
	}
	drift := stream.Position() - held
	if !stream.Paused() || drift.Abs() > 40*time.Millisecond {
		t.Fatalf("paused %v, drift %v", stream.Paused(), drift)
	}
	n.togglePlayback()
	for stream.Position() < held+100*time.Millisecond {
		tick()
	}
	at := stream.Position()
	start := time.Now()
	for stream.Position() < at+1300*time.Millisecond {
		tick()
	}
	elapsed := time.Since(start)
	end := stream.Position()
	speed := float64(end-at) / float64(elapsed)
	blue := view.Image().RGBAAt(32, 24).B
	t.Logf("%s 2x pause=%v drift=%v resume=%v to %v in %v speed=%.3fx blue=%d", runtime.GOARCH, held, drift, at, end, elapsed, speed, blue)
	if blue < 180 || speed < 1.7 || speed > 2.3 || stream.Paused() || n.currentPlaybackRate() != 2 {
		t.Fatal("expected blue and 2x after resume")
	}
}
