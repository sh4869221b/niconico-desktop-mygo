package main

import (
	"bytes"
	"image"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestStartMeasuresNegativeAndFixedCues(t *testing.T) {
	blocked := commentAuthor{ID: "muted"}
	rows := []timedComment{
		{VposMs: 0, Body: "flow"},
		{VposMs: 0, Body: "fixed", Commands: []string{"ue"}},
		{VposMs: 0, Body: "ignored", author: blocked},
		{VposMs: 0, Body: "flow"},
		{VposMs: 4400, Body: "after seek"},
		{VposMs: 8400, Body: "later", Commands: []string{"shita"}},
	}
	cues := makeDanmakuCues(rows)
	keys := startMeasureKeys(cues, 0, func(i uint16) bool { return rows[i].author == blocked })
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
	var cache *danmakuStartBatch
	var layer ui.Element
	view := ui.NewTester(func() {
		layer = danmakuTestLayer(func(p *ui.Painter) {
			if selected != nil {
				selected.paintWithStart(p, r, cues, 0, cache)
			}
		})
	}, 600, 360)
	selected = &base
	layer.Repaint()
	view.Frame()
	before := view.Image()
	selected = nil
	layer.Repaint()
	view.Frame()
	selected = &candidate
	cache = &danmakuStartBatch{entries: work.snapshot(), throughMS: startMetricsWindow.Milliseconds()}
	layer.Repaint()
	view.Frame()
	after := view.Image()
	if len(cache.entries) != 0 || !reflect.DeepEqual(base.active, candidate.active) || !bytes.Equal(before.Pix, after.Pix) {
		t.Fatal("prepared dimensions changed placement, counts or pixels")
	}
}

func TestStartMeasuresLateArrivalKeepsNormalInstall(t *testing.T) {
	data := &nativeCommentData{
		rows: []timedComment{{Body: "late", VposMs: 0}},
	}
	data.cues = makeDanmakuCues(data.rows)
	stream, err := ui.NewVideoPlayer(danmakuTestVideo{image.NewRGBA(image.Rect(0, 0, 40, 30))})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	n := &nativePlayer{stream: stream}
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

func TestStartMetricsSurviveUntilLaterOpeningFrames(t *testing.T) {
	r := ui.Rect{W: 520, H: 292.5}
	cues := makeDanmakuCues([]timedComment{
		{Body: "開幕", VposMs: 0},
		{Body: "100 ms 固定 👩‍💻", VposMs: 100, Commands: []string{"ue"}},
		{Body: "境界の固定 مرحبا", VposMs: 179, Commands: []string{"shita"}},
	})
	geometry := startView(r, 1280, 720, 1, 26)
	w := &danmakuStartWork{view: geometry}
	w.run(startMeasureKeys(cues, 0, nil), sharedDanmakuExtent, func() bool { return true })
	if w.published.Load() != 3 {
		t.Fatal("opening batch did not include later cues")
	}
	n := &nativePlayer{startMetrics: w}
	var ref danmakuOverlay
	var selected *danmakuOverlay
	var start *danmakuStartBatch
	var ms int64
	var layer ui.Element
	view := ui.NewTester(func() {
		layer = danmakuTestLayer(func(p *ui.Painter) {
			if selected != nil {
				selected.paintWithStart(p, r, cues, ms, start)
			}
		})
	}, 600, 360)
	for i, at := range []int64{0, 100, 167, 192} {
		ms = at
		selected = &ref
		start = nil
		layer.Repaint()
		view.Frame()
		before := view.Image()
		selected = nil
		layer.Repaint()
		view.Frame()
		selected = &n.danmaku
		start = n.useStartMetrics(geometry, time.Duration(at)*time.Millisecond)
		if start == nil {
			t.Fatalf("lost the opening batch at %d ms", at)
		}
		layer.Repaint()
		view.Frame()
		after := view.Image()
		if !reflect.DeepEqual(ref.active, n.danmaku.active) || !bytes.Equal(before.Pix, after.Pix) {
			t.Fatalf("order, placement or pixels changed at %d ms", at)
		}
		for j, cue := range cues {
			want := cue.start > at
			if _, ok := start.entries[cue.measureKey()]; ok != want {
				t.Fatalf("cue %d retained=%t at %d ms, want %t", j, ok, at, want)
			}
		}
		n.danmaku.prepareUpcomingWithStart(cues, at, func() bool { return true }, start)
		if len(n.danmaku.prewarm.prepared) != 0 {
			t.Fatal("ordinary prewarm repeated an opening measurement")
		}
		if (n.startMetrics == nil) != (i == 3) {
			t.Fatalf("unexpected lifetime at %d ms", at)
		}
	}
	if n.useStartMetrics(geometry, 200*time.Millisecond) != nil {
		t.Fatal("expired batch returned after the crossing frame")
	}
}

func TestStartMetricsDiscardAdoptedBatchOnChanges(t *testing.T) {
	r := ui.Rect{W: 750, H: 500}
	geometry := startView(r, 1280, 720, 1, 26)
	context := 5 * time.Second
	for _, c := range []struct {
		name     string
		change   func(*nativePlayer) danmakuStartView
		position time.Duration
	}{
		{"viewport", func(*nativePlayer) danmakuStartView { return startView(ui.Rect{W: 720, H: 440}, 1280, 720, 1, 26) }, context + 100*time.Millisecond},
		{"DPI", func(*nativePlayer) danmakuStartView { return startView(r, 1280, 720, 2, 26) }, context + 100*time.Millisecond},
		{"video resolution", func(*nativePlayer) danmakuStartView { return startView(r, 1920, 1080, 1, 26) }, context + 100*time.Millisecond},
		{"font", func(*nativePlayer) danmakuStartView { return startView(r, 1280, 720, 1, 39) }, context + 100*time.Millisecond},
		{"comment generation", func(n *nativePlayer) danmakuStartView { n.commentGeneration++; return geometry }, context + 100*time.Millisecond},
		{"target", func(n *nativePlayer) danmakuStartView { n.startTarget = 0; return geometry }, context + 100*time.Millisecond},
		{"seek", func(n *nativePlayer) danmakuStartView { n.seek(time.Second, "test"); return geometry }, context + 100*time.Millisecond},
		{"reload or quality change", func(n *nativePlayer) danmakuStartView { p := playerWindow{native: n}; p.stopNative(); return geometry }, context + 100*time.Millisecond},
		{"NG", func(n *nativePlayer) danmakuStartView { n.applyCommentNG(nil); return geometry }, context + 100*time.Millisecond},
		{"exit", func(n *nativePlayer) danmakuStartView { p := playerWindow{native: n}; p.stopNative(); return geometry }, context + 100*time.Millisecond},
		{"position moved backward", func(*nativePlayer) danmakuStartView { return geometry }, context - 16*time.Millisecond},
		{"position jumped forward", func(*nativePlayer) danmakuStartView { return geometry }, context + 600*time.Millisecond},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := &danmakuStartWork{view: geometry, target: context, generation: 4, batch: &danmakuStartBatch{
				entries:   map[commentMeasureKey]commentMeasure{{body: "fixed", fixed: true}: {width: 10, height: 10}},
				throughMS: (context + startMetricsWindow).Milliseconds(),
			}, last: context}
			w.cancelled.Store(true) // Background collection has already stopped.
			n := &nativePlayer{startMetrics: w, startTarget: context, commentGeneration: 4, cancel: func() {}}
			actual := c.change(n)
			if n.useStartMetrics(actual, c.position) != nil || n.startMetrics != nil {
				t.Fatal("retained an invalidated batch")
			}
		})
	}
	key := commentMeasureKey{body: "same label", fixed: true}
	b := &danmakuStartBatch{entries: map[commentMeasureKey]commentMeasure{key: {width: 23, height: 19}}, throughMS: 180}
	if _, ok := b.lookup(danmakuCue{start: 181}, key); ok {
		t.Fatal("a cue outside the opening range used the batch")
	}
}

func TestStartGateWaitsOnlyForDenseRecentProgress(t *testing.T) {
	now := time.Unix(20, 0)
	for _, c := range []struct {
		name         string
		age          time.Duration
		ready, total int32
		done         bool
	}{
		{"ordinary", 0, 2, 8, false},
		{"no comments", 0, 0, 0, false},
		{"not yet received or failed", 0, 0, 112, true},
		{"not yet making progress", 0, 0, 112, false},
		{"already prepared", 0, 112, 112, false},
		{"worker finished without all entries", 0, 9, 112, true},
		{"stalled", startGateStall, 17, 112, false},
		{"invalid clock", -time.Millisecond, 17, 112, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			var gate danmakuStartGate
			if gate.hold(now, c.age, c.ready, c.total, c.done) || !gate.deadline.IsZero() {
				t.Fatal("unnecessary startup wait")
			}
		})
	}
	var completed, stalled, capped danmakuStartGate
	if !completed.hold(now, 8*time.Millisecond, 8, 112, false) ||
		!completed.hold(now.Add(30*time.Millisecond), 5*time.Millisecond, 40, 112, false) ||
		completed.hold(now.Add(60*time.Millisecond), 0, 112, 112, false) {
		t.Fatal("progress did not keep the hold until completion")
	}
	if !stalled.hold(now, 0, 8, 112, false) || stalled.hold(now.Add(startGateStall), startGateStall, 8, 112, false) {
		t.Fatal("lack of progress did not release the hold")
	}
	if !capped.hold(now, 0, 8, 112, false) ||
		!capped.hold(now.Add(startGateLimit-time.Millisecond), 0, 111, 112, false) ||
		capped.hold(now.Add(startGateLimit), 0, 111, 112, false) {
		t.Fatal("hold exceeded its cap")
	}
}
