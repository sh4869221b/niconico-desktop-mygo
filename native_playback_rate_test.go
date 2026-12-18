package main

import (
	"image"
	"strings"
	"testing"
	"time"

	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

func TestNativePlayerPlaybackRateControl(t *testing.T) {
	stream, err := ui.NewVideoPlayer(danmakuTestVideo{image.NewRGBA(image.Rect(0, 0, 40, 30))})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	stream.Pause()
	n := &nativePlayer{stream: stream, recorded: true}
	p := &playerWindow{native: n}
	b := &browser{player: p}
	view := ui.NewTester(func(c *ui.Context) { b.drawPlayer(p, c) }, 760, 480)
	view.SetScale(1.5)
	for i := 0; i < 20 && !view.Focused("再生速度"); i++ {
		view.Key(0, ui.KeyTab)
	}
	if !view.Focused("再生速度") {
		t.Fatal("playback speed is not keyboard focusable")
	}
	view.Key(0, ui.KeySpace)
	view.Key(0, ui.KeyDown)
	view.Key(0, ui.KeyDown)
	view.Key(0, ui.KeyEnter)
	if stream.Rate() != 1.5 || n.currentPlaybackRate() != 1.5 || !stream.Paused() {
		t.Fatalf("speed %.2f; pause state %t", stream.Rate(), stream.Paused())
	}
	// Exercise the failure path without depending on a Windows codec rejecting a supported menu item.
	n.setPlaybackRate(-1)
	view.Frame()
	status, ok := view.AccessByRole(ui.RoleStatus, n.playbackRateNotice)
	if !ok || status.Offscreen || status.Bounds.H <= 0 || !view.Focused("再生速度") {
		t.Fatalf("rejection must be visible without scrolling or moving focus: %+v", status)
	}
	stream.Seek(250 * time.Millisecond)
	if stream.Rate() != 1.5 || !stream.Paused() {
		t.Fatal("seek changed speed or pause state")
	}
	state := b.captureNativeQuality(n, screenRoute{})
	replacement, err := ui.NewVideoPlayer(danmakuTestVideo{image.NewRGBA(image.Rect(0, 0, 40, 30))})
	if err != nil {
		t.Fatal(err)
	}
	defer replacement.Close()
	p.native = &nativePlayer{stream: replacement, recorded: true}
	state.apply(p.native)
	if p.native.pauseRequested {
		replacement.Pause()
	}
	view.Frame()
	if replacement.Rate() != 1.5 || !replacement.Paused() || p.native.restorePlaybackRate != 0 {
		t.Fatal("quality replacement did not restore the accepted speed and pause state")
	}
}

func TestNativePlaybackRateRejection(t *testing.T) {
	stream, err := ui.NewVideoPlayer(danmakuTestVideo{image.NewRGBA(image.Rect(0, 0, 40, 30))})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	n := &nativePlayer{stream: stream}
	n.setPlaybackRate(1.5)
	n.setPlaybackRate(-1)
	if stream.Rate() != 1.5 || n.currentPlaybackRate() != 1.5 || !strings.Contains(n.playbackRateNotice, "1.5× を維持") {
		t.Fatalf("rejected rate changed selection or lost notice: %g, %s", stream.Rate(), n.playbackRateNotice)
	}
	n.setPlaybackRate(1)
	if n.playbackRateNotice != "" || n.currentPlaybackRate() != 1 {
		t.Fatal("successful rate change did not clear notice")
	}
}
