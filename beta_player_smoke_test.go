package main

import (
	"image"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

type lateDurationVideo struct {
	danmakuTestVideo
	duration time.Duration
}

func (v *lateDurationVideo) Duration() time.Duration { return v.duration }

func TestNativeControlsFollowLateDurationAndPosition(t *testing.T) {
	decoder := &lateDurationVideo{danmakuTestVideo: danmakuTestVideo{image.NewRGBA(image.Rect(0, 0, 40, 30))}}
	stream, err := ui.NewVideoPlayer(decoder)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	stream.Pause()
	n := &nativePlayer{stream: stream, recorded: true}
	p := &playerWindow{native: n}
	b := &browser{player: p}
	view := ui.NewTester(func() { b.drawPlayer(p) }, 1060, 700)
	if _, ok := view.AccessNamed("再生位置"); ok {
		t.Fatal("a seek control appeared before duration was available")
	}
	decoder.duration = time.Minute
	stream.Seek(5 * time.Second)
	view.Frame()
	if !view.HasText("0:05 / 1:00") {
		t.Fatal("the clock did not follow the newly available duration and seek")
	}
	if info, ok := view.AccessNamed("再生位置"); !ok || info.Offscreen || info.Max <= 0 {
		t.Fatalf("late duration did not expose the seek control: %+v", info)
	}
}

func TestOfficialPlayerStatusUpdatesAfterMount(t *testing.T) {
	p := &playerWindow{target: home + "watch/sm9", status: "再生を準備しています…"}
	view := ui.NewTester(func() { p.draw(func(playbackMode) {}) }, 1060, 700)
	if !view.HasText(p.status) {
		t.Fatal("opening status missing")
	}
	p.status = ""
	p.invalidateWebPlayer()
	view.Frame()
	if view.HasText("再生を準備しています…") {
		t.Fatal("stale placeholder after load started")
	}
	p.failWebPlayer(p.target, "動画を読み込めませんでした。", true)
	view.Frame()
	if !view.HasText(p.status) || !view.HasText("公式プレーヤーを再試行") {
		t.Fatal("failure after mounting did not expose recovery")
	}
}
