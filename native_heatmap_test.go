package main

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestCommentDensityUsesVisibleVideoTimes(t *testing.T) {
	blocked := commentAuthor{ID: "filtered"}
	rows := []timedComment{{VposMs: -1}, {VposMs: 0}, {VposMs: 1999}, {VposMs: 2000, author: blocked}, {VposMs: 100499}, {VposMs: 100500}, {VposMs: 100501}}
	n := &nativePlayer{allComments: rows, allCues: makeDanmakuCues(rows)}
	n.applyCommentNG(nil)
	d := 100500 * time.Millisecond
	h := n.commentDensity(d)
	if h.step != 2*time.Second || len(h.counts) != 51 || h.counts[0] != 2 || h.counts[1] != 1 || h.counts[50] != 2 || h.peak != 2 {
		t.Fatalf("wrong time bins: %+v", h)
	}
	n.applyCommentNG(map[commentAuthor]bool{blocked: true})
	if n.commentDensity(d).counts[1] != 0 {
		t.Fatal("NG edit did not invalidate the cache")
	}
	if h := n.commentDensity(2 * time.Second); len(h.counts) != 2 || h.counts[1] != 1 {
		t.Fatalf("duration changed: %+v", h)
	}
}

func TestHeatmapOnNativeSeekSlider(t *testing.T) {
	s, err := testNativePlaybackStream()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.Pause()
	n := &nativePlayer{stream: s, recorded: true, commentsLoading: true, hideCommentPanel: true}
	p := &playerWindow{native: n}
	b := &browser{index: -1, closed: true, closeHelpAcknowledged: true, player: p, playbackPath: filepath.Join(t.TempDir(), "playback.json")}
	var inset float32
	v := ui.NewTester(func(c *ui.Context) { b.drawPlayer(p, c); inset = c.Theme().Space(2.5) }, 960, 560)
	hover := func(want string) (float32, float32) {
		t.Helper()
		r, ok := v.Find("再生位置")
		if !ok {
			t.Fatal("missing seek slider")
		}
		x, y := r.X+inset+(r.W-2*inset)*15.5/60, r.Y+r.H-3
		v.Move(x, y)
		v.Advance(time.Second)
		if !v.HasText(want) {
			t.Fatalf("missing %q at %v,%v in %v: %v", want, x, y, r, v.Texts())
		}
		return x, y
	}
	hover("コメントを読み込んでいます")
	rows := []timedComment{{VposMs: 15000, Body: "A"}, {VposMs: 15999, Body: "B"}}
	n.commentsLoading = false
	n.stagedComments = &nativeCommentData{rows: rows, cues: makeDanmakuCues(rows)}
	v.Frame()
	hover("0:15～0:16  2件")
	cached := &n.heatmap.counts[0]
	s.SetRate(2)
	v.SetSize(1140, 640)
	x, y := hover("0:15～0:16  2件")
	if cached != &n.heatmap.counts[0] {
		t.Fatal("resize rebuilt time bins")
	}
	img := v.Image()
	if img.At(int(x), int(y)) == img.At(int(x)+20, int(y)) {
		t.Fatal("peak missing at hovered time")
	}
	v.ClickAt(x, y)
	if s.Playing() || s.Position() < 15*time.Second || s.Position() >= 16*time.Second {
		t.Fatalf("click: %v", s.Position())
	}
	v.Key(0, ui.KeyRight)
	if s.Position() < 20*time.Second || s.Position() >= 21*time.Second {
		t.Fatalf("keyboard: %v", s.Position())
	}
	r, _ := v.Find("再生位置")
	v.Press(x, y)
	v.Move(r.X+r.W/2, y)
	v.Release(r.X+r.W/2, y)
	if s.Position() != 30*time.Second || s.Playing() {
		t.Fatalf("drag: %v", s.Position())
	}
	settings := ui.NewTester(b.draw, 1200, 1050)
	if err := settings.Click("設定"); err != nil {
		t.Fatal(err)
	}
	if err := settings.Click("独自プレーヤーのシークバーにコメント密度を表示"); err != nil {
		t.Fatal(err)
	}
	saved, err := loadNativeDisplay(b.nativeDisplayPath())
	if err != nil || !saved.HideHeatmap {
		t.Fatalf("setting: %+v %v", saved, err)
	}
	v.Frame()
	if r2, _ := v.Find("再生位置"); r2.H >= r.H {
		t.Fatal("density still visible")
	}
	v.Key(0, ui.KeyRight)
	if s.Position() != 35*time.Second {
		t.Fatalf("hidden slider: %v", s.Position())
	}
	b.nativeDisplay.HideHeatmap = false
	p.native = &nativePlayer{stream: s, recorded: true, hideCommentPanel: true}
	v.Frame()
	hover("コメント未取得")
	p.native.stagedComments = &nativeCommentData{notice: "no comments"}
	v.Frame()
	hover("表示対象のコメント 0件")
	if v.HasText("0:15～0:16") || p.native.commentGeneration != 0 {
		t.Fatal("old density or extra request")
	}
}
