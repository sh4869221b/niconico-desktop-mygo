//go:build mygo_experiment_mpv

package main

import (
	"image"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestSyntheticMPVNativeView(t *testing.T) {
	s, err := ui.NewVideoPlayer(danmakuTestVideo{image.NewRGBA(image.Rect(0, 0, 160, 90))})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	n := syntheticMPVPlayer(s)
	var pos time.Duration
	var active bool
	v := ui.NewTester(func(c *ui.Context) { active = drawSyntheticMPV(c, n, pos) }, 720, 440)
	v.Frame()
	if active || len(n.comments) != 3 || n.commentViewport.W <= 0 {
		t.Fatalf("initial active=%t cues=%d viewport=%+v ready=%t", active, len(n.comments), n.commentViewport, s.Ready())
	}
	pos = time.Second
	v.Frame()
	if !active || !v.HasText("合成 A") {
		t.Fatal("first cue absent from native video view")
	}
	pos = 3 * time.Second
	v.Frame()
	if !active || !v.HasText("合成 B") {
		t.Fatal("second cue absent from native video view")
	}
	pos = 11 * time.Second
	v.Frame()
	if active || v.HasText("合成 A") {
		t.Fatal("expired overlay still present")
	}
}
