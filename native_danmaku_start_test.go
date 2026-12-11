package main

import (
	"bytes"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestStartMeasuresNegativeAndFixedCues(t *testing.T) {
	blocked := commentAuthor{ID: "muted"}
	cues := makeDanmakuCues([]timedComment{
		{VposMs: 0, Body: "flow"},
		{VposMs: 0, Body: "fixed", Commands: []string{"ue"}},
		{VposMs: 0, Body: "ignored", author: blocked},
		{VposMs: 0, Body: "flow"},
		{VposMs: 4400, Body: "after seek"},
		{VposMs: 8400, Body: "later", Commands: []string{"shita"}},
	})
	keys := startMeasureKeys(cues, 0, map[commentAuthor]bool{blocked: true})
	if len(keys) != 2 || keys[0].body != "flow" || !keys[1].fixed {
		t.Fatalf("unexpected opening selection: %v", keys)
	}
	keys = startMeasureKeys(cues, 5*time.Second, nil)
	if len(keys) != 1 || keys[0].body != "after seek" {
		t.Fatalf("unexpected seek selection: %v", keys)
	}
}

func TestStartMeasuresRequireMatchingPlayback(t *testing.T) {
	r := ui.Rect{W: 750, H: 500}
	guess := startView(r, 0, 0, 1, 26)
	actual := startView(r, 1280, 720, 1, 26)
	target := 5 * time.Second
	w := &danmakuStartWork{view: guess, target: target, generation: 2}
	if !w.reusable(actual, 2, target, target) || w.snapshot() != nil {
		t.Fatal("matching unprepared worker must pass without dimensions")
	}
	for _, different := range []danmakuStartView{
		startView(r, 0, 0, 1, 26),
		startView(r, 640, 480, 1, 26),
		startView(r, 1280, 720, 1.5, 26),
		startView(r, 1280, 720, 1, 39),
		startView(ui.Rect{W: 780, H: 500}, 1280, 720, 1, 26),
	} {
		if w.reusable(different, 2, target, target) {
			t.Fatalf("reused stale dimensions with %+v", different)
		}
	}
	if w.reusable(actual, 3, target, target) || w.reusable(actual, 2, 0, target) || w.reusable(actual, 2, target, target+time.Second) {
		t.Fatal("reused another comment generation or playback target")
	}
	w.view = actual
	if w.reusable(startView(r, 1920, 1080, 1, 26), 2, target, target) {
		t.Fatal("ignored changed known resolution")
	}
}

func TestStartMeasuresCancelledByNGSeekAndClose(t *testing.T) {
	for name, change := range map[string]func(*nativePlayer){
		"NG":      func(n *nativePlayer) { n.applyCommentNG(nil) },
		"seek":    func(n *nativePlayer) { n.seek(2*time.Second, "test") },
		"close":   func(n *nativePlayer) { p := playerWindow{native: n}; p.stopNative() },
		"display": func(n *nativePlayer) { (&browser{}).applyNativeDisplay(n, false) },
	} {
		t.Run(name, func(t *testing.T) {
			w := &danmakuStartWork{}
			n := &nativePlayer{startMetrics: w, cancel: func() {}}
			change(n)
			if n.startMetrics != nil || !w.cancelled.Load() {
				t.Fatal("obsolete work survived")
			}
		})
	}
}

func TestStartMeasurementsPublishWithoutWaiting(t *testing.T) {
	keys := []commentMeasureKey{{body: "first", size: 26}, {body: "second", size: 26}}
	w := &danmakuStartWork{view: danmakuStartView{width: 640, height: 360}}
	shaping, finish := make(chan struct{}), make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		w.run(keys, func(body string, _ ui.Font, _ float32, _ bool) (float32, float32) {
			if body == "second" {
				close(shaping)
				<-finish
			}
			return 30, 20
		}, func() bool { return true })
	})
	<-shaping
	snapshot := w.snapshot()
	w.cancelled.Store(true)
	close(finish)
	wg.Wait()
	if len(snapshot) != 1 || snapshot[keys[0]].height != 20 || w.published.Load() != 1 {
		t.Fatalf("partial snapshot or cancellation failed: %v", snapshot)
	}
}

func TestStartMeasuresKeepUIPlacement(t *testing.T) {
	r := ui.Rect{W: 520, H: 300}
	cues := makeDanmakuCues([]timedComment{
		{Body: "漢字 🧑‍💻 مرحبا é", VposMs: 0},
		{Body: "冒頭の固定コメント\n　𠮷 مرحبا", VposMs: 0, Commands: []string{"big", "ue"}},
		{Body: "次のコメント", VposMs: 260, Commands: []string{"shita"}},
	})
	work := &danmakuStartWork{view: danmakuStartView{width: r.W, height: r.H}}
	work.run(startMeasureKeys(cues, 0, nil), sharedDanmakuExtent, func() bool { return true })
	if work.published.Load() != 2 {
		t.Fatal("opening dimensions were not measured")
	}
	var base, candidate danmakuOverlay
	var selected *danmakuOverlay
	var cache map[commentMeasureKey]commentMeasure
	view := ui.NewTester(func(c *ui.Context) {
		if selected != nil {
			selected.drawWithStartMetrics(c, r, cues, 0, cache)
		}
	}, 600, 360)
	selected = &base
	view.Frame()
	before := view.Image()
	selected = nil
	view.Frame()
	selected = &candidate
	cache = work.snapshot()
	view.Frame()
	after := view.Image()
	if len(cache) != 0 || !reflect.DeepEqual(base.active, candidate.active) || !bytes.Equal(before.Pix, after.Pix) {
		t.Fatal("prepared dimensions changed placement, counts or pixels")
	}
}

func TestStartMeasuresLateArrivalKeepsNormalInstall(t *testing.T) {
	data := &nativeCommentData{
		rows: []timedComment{{Body: "late", VposMs: 0}},
	}
	data.cues = makeDanmakuCues(data.rows)
	n := &nativePlayer{stream: &ui.VideoPlayer{}}
	n.installComments(nil)
	if len(n.comments) != 0 {
		t.Fatal("a pending response affected display")
	}
	n.stagedComments, n.commentGeneration = data, 2
	old := &danmakuStartWork{source: &nativeCommentData{}, generation: 1}
	n.startMetrics = old
	n.installComments(nil)
	if !old.cancelled.Load() || len(n.comments) != 1 || len(n.commentRows) != 1 || n.comments[0].start != -1000 {
		t.Fatal("late comments or stale result changed ordinary installation")
	}
}
