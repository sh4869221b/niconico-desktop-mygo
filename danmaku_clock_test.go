package main

import (
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
	"image"
	"path/filepath"
	"testing"
	"time"
)

func TestIndependentDanmakuClock(t *testing.T) {
	v, err := ui.NewVideoPlayer(danmakuTestVideo{frame: image.NewRGBA(image.Rect(0, 0, 64, 36))})
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	v.SetRate(2)
	cues := makeDanmakuCues([]timedComment{{Body: "時計テスト", VposMs: 1000}})
	builds := 0
	p := &nativePlayer{stream: v, showComments: true, comments: cues}
	w := ui.NewTester(func(c *ui.Context) {
		builds++
		ui.Column(c).Fill().Children(func() { drawNativeVideo(c, p, v.Position(), nil) })
	}, 640, 360)
	w.Advance(100 * time.Millisecond)
	start, mark := p.danmaku.Last, builds
	w.Advance(time.Second / 2)
	if p.danmaku.Last-start < 950 || len(p.danmaku.Active) != 1 || builds != mark {
		t.Fatalf("overlay %d -> %d, active %d, extra video builds %d", start, p.danmaku.Last, len(p.danmaku.Active), builds-mark)
	}
	p.danmakuFPS = 30
	w.Frame()
	last := p.danmaku.Last
	w.Advance(20 * time.Millisecond)
	if p.danmaku.Last != last {
		t.Fatal("advanced before 30 fps deadline")
	}
	w.Advance(20 * time.Millisecond)
	if p.danmaku.Last == last {
		t.Fatal("missed 30 fps deadline")
	}
	v.Pause()
	w.Frame()
	last = p.danmaku.Last
	w.Advance(time.Second / 4)
	if p.danmaku.Last != last || w.FramePending() {
		t.Fatal("paused overlay still animating")
	}
	v.Play()
	p.showComments = false
	w.Frame()
	last = p.danmaku.Last
	w.Advance(time.Second / 4)
	if p.danmaku.Last != last || w.FramePending() {
		t.Fatal("hidden overlay still animating")
	}
	p.showComments = true
	w.Frame()
	if p.danmaku.Last != v.Position().Milliseconds() {
		t.Fatal("resumed at stale position")
	}
}

func TestNativeDisplayFPS(t *testing.T) {
	b := &browser{playbackPath: filepath.Join(t.TempDir(), "playback.json")}
	for _, fps := range []int{0, 30, 60, 120, -1, 31} {
		b.nativeDisplay = nativeDisplayPreferences{Danmaku: "show", DanmakuFPS: fps, HideComments: true}
		b.saveNativeDisplay()
		got, err := loadNativeDisplay(b.nativeDisplayPath())
		want := fps
		if fps == -1 || fps == 31 {
			want = 0
		}
		if err != nil || got.DanmakuFPS != want || got.Danmaku != "show" || !got.HideComments {
			t.Fatal(fps, got, err)
		}
	}
}
