package main

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sh4869221b/niconico-mygo-shared/danmaku"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

func TestDanmakuPrewarmKeepsRenderedFrames(t *testing.T) {
	// Use the same device origin, clock, font state and paint hook for both
	// arms. A blank frame isolates the two pixel captures from prior damage.
	cues := benchmarkCues(true, true)
	var control, candidate danmakuOverlay
	var selected *danmakuOverlay
	r := ui.Rect{W: 320, H: 180}
	var ms, frame int64
	view := ui.NewTesterWith(func(c *ui.Context) {
		if selected == nil {
			return
		}
		d := selected
		box := ui.Box(c).Size(r.W, r.H)
		d.draw(c, r, cues, ms)
		revision := d.Prewarm.Revision
		box.DrawOver(func(p *ui.Painter, bounds ui.Rect) {
			if d == &candidate {
				d.prepareFrame(bounds, p.Scale(), cues, ms, time.UnixMilli(frame), revision)
			}
		})
	}, 450, 300, ui.TesterOptions{Now: time.Unix(1, 0)})
	prepared := false
	for i, at := range []int64{0, 16, 32, 50, 66, 83, 100, 150, 200, 800, 3000, 100, 125, 150, 200, 225, 250} {
		ms, frame = at, int64(i)
		selected = nil
		switch i {
		case 9:
			// Reference the original resize path, which measured every cue again.
			clear(control.Measures)
			r.W = 380
		case 10:
			view.SetScale(1.5)
		case 13:
			clear(control.Measures)
			r.W = 280
		case 14:
			clear(control.Measures)
			r.H = 160
		case 15:
			cues = cues[50:]
			control.InvalidateLayout()
			candidate.InvalidateLayout()
		}
		view.Frame()
		selected = &control
		view.Frame()
		before := view.Image()
		selected = nil
		view.Frame()
		selected = &candidate
		view.Frame()
		after := view.Image()
		if !reflect.DeepEqual(control.Active, candidate.Active) {
			t.Fatalf("placement or dimensions differ at frame %d, %d ms", i, at)
		}
		if before.Bounds() != after.Bounds() || !bytes.Equal(before.Pix, after.Pix) {
			t.Fatalf("raster differs at frame %d, %d ms (%v / %v)", i, at, before.Bounds(), after.Bounds())
		}
		prepared = prepared || len(candidate.Prewarm.Prepared) > 0
	}
	if !prepared {
		t.Fatal("comparison never warmed a measurement")
	}
}

func pendingDanmaku(t *testing.T, n *nativePlayer) ([]danmaku.Cue, ui.Rect, uint64) {
	t.Helper()
	cues := benchmarkCues(false, true)
	for i := range cues {
		cues[i].Start += 1100
	}
	rect := ui.Rect{W: 320, H: 180}
	n.danmaku.Width, n.danmaku.Height = rect.W, rect.H
	n.danmaku.Prewarm.SetScale(1)
	n.danmaku.prepareUpcoming(cues, 0, func() bool { return true })
	if len(n.danmaku.Prewarm.Prepared) != danmakuMeasuresPerFrame {
		t.Fatal("test setup did not prepare the upcoming frame")
	}
	return cues, rect, n.danmaku.Prewarm.Revision
}

func TestDanmakuPrewarmPromotesPreparedDimensions(t *testing.T) {
	n := &nativePlayer{}
	cues, _, _ := pendingDanmaku(t, n)
	d := &n.danmaku
	key := measureKey(cues[0])
	want, ok := d.Prewarm.Prepared[key]
	if !ok {
		t.Fatal("first upcoming cue was not prepared")
	}
	if got := d.MeasureCue(cues[0]); got != want || d.Measures[key] != want {
		t.Fatal("draw did not use the prepared dimensions")
	}
	if _, ok := d.Prewarm.Prepared[key]; ok {
		t.Fatal("a consumed entry remained in the speculative cache")
	}
}

func TestDanmakuPrewarmRetains96Dimensions(t *testing.T) {
	const limit = 96
	cues := benchmarkCues(false, true)[:limit+1]
	for i := range cues {
		start := 1000 + int64(i)
		cues[i].End += start - cues[i].Start
		cues[i].Start = start
	}
	var d danmakuOverlay
	var ms int64
	r := ui.Rect{W: 320, H: 180}
	view := ui.NewTester(func(c *ui.Context) { d.draw(c, r, cues, ms) }, 420, 250)
	view.Frame()
	for range (len(cues) + 3) / 4 {
		d.prepareUpcoming(cues, ms, func() bool { return true })
	}
	if got := len(d.Prewarm.Prepared); got != limit {
		t.Fatalf("retained %d dimensions, want %d", got, limit)
	}
	if _, ok := d.Prewarm.Prepared[measureKey(cues[limit-1])]; !ok {
		t.Fatal("96th dimension was not prepared")
	}
	nextKey := measureKey(cues[limit])
	if _, ok := d.Prewarm.Prepared[nextKey]; ok {
		t.Fatal("97th dimension exceeded the cache limit")
	}

	firstKey := measureKey(cues[0])
	want := d.Prewarm.Prepared[firstKey]
	ms = cues[0].Start
	view.Frame()
	if got, ok := d.Measures[firstKey]; !ok || got != want || len(d.Prewarm.Prepared) != limit-1 {
		t.Fatal("drawing the first cue did not consume its prepared dimension")
	}
	d.prepareUpcoming(cues, ms, func() bool { return true })
	if _, ok := d.Prewarm.Prepared[nextKey]; !ok || len(d.Prewarm.Prepared) != limit {
		t.Fatal("97th dimension did not use the slot freed by drawing")
	}
}

func TestDanmakuInvalidationDiscardsPendingPaint(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*nativePlayer)
	}{
		{"seek", func(n *nativePlayer) { n.seek(time.Second, "test") }},
		{"NG edit", func(n *nativePlayer) { n.applyCommentNG(nil) }},
		{"display setting", func(n *nativePlayer) { (&browser{}).applyNativeDisplay(n, true) }},
		{"font size", func(n *nativePlayer) { n.danmaku.setFontSize(39) }},
		{"video switch", func(n *nativePlayer) { (&playerWindow{native: n}).stopNative() }},
		{"DPI change", func(n *nativePlayer) { n.danmaku.Prewarm.SetScale(1.5) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := newNativeAttempt(screenRoute{}, 0, false, func() {})
			cues, rect, oldRevision := pendingDanmaku(t, n)
			tc.change(n)
			n.danmaku.prepareFrame(rect, 1, cues, 0, time.UnixMilli(16), oldRevision)
			if len(n.danmaku.Prewarm.Prepared) != 0 {
				t.Fatal("stale paint retained or repopulated prepared dimensions")
			}
		})
	}
}

func TestDanmakuPrewarmBudgets(t *testing.T) {
	n := &nativePlayer{}
	cues, rect, _ := pendingDanmaku(t, n)
	d := &n.danmaku
	d.Prewarm.Reset()
	visited := 0
	d.prepareUpcoming(cues, 0, func() bool {
		ok := visited == 0
		visited++
		return ok
	})
	if len(d.Prewarm.Prepared) != 1 {
		t.Fatal("another measurement started after the deadline")
	}

	d.Prewarm.Reset()
	// Give the retention test enough eligible cues within the lookahead.
	for i := range cues {
		cues[i].Start = 100 + int64(i)
	}
	for range 50 {
		d.prepareUpcoming(cues, 0, func() bool { return true })
	}
	if len(d.Prewarm.Prepared) != danmakuPreparedLimit {
		t.Fatal("prepared cache limit was not applied")
	}

	d.Prewarm.Reset()
	d.Measures = make(map[danmaku.MeasureKey]danmaku.Metrics)
	for _, cue := range cues[:danmakuScanLimit] {
		d.Measures[measureKey(cue)] = danmaku.Metrics{FitWidth: d.Width}
	}
	visited = 0
	d.prepareUpcoming(cues, 0, func() bool {
		visited++
		return true
	})
	if visited != danmakuScanLimit || len(d.Prewarm.Prepared) != 0 {
		t.Fatal("cache hits exceeded the lookahead scan limit")
	}

	for i := 200; i < len(cues); i++ {
		cues[i].Start += danmakuLookaheadMS
	}
	d.Next = 200
	d.prepareUpcoming(cues, 0, func() bool { return true })
	if len(d.Prewarm.Prepared) != 0 {
		t.Fatal("measured outside the media-time horizon")
	}

	d.Next = 0
	revision := d.Prewarm.Revision
	d.prepareFrame(ui.Rect{W: rect.W + 20, H: rect.H}, 1, cues, 0, time.UnixMilli(16), d.Prewarm.Revision)
	if len(d.Prewarm.Prepared) != 0 || revision == d.Prewarm.Revision {
		t.Fatal("prepared against a stale video rectangle")
	}
}

func TestDanmakuWidthOnlyReusesMovingMeasurements(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		changeHeight, changeScale bool
		wantScroll                bool
	}{
		{name: "width only", wantScroll: true},
		{name: "height", changeHeight: true},
		{name: "DPI then width", changeScale: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cues := makeDanmakuCues([]timedComment{
				{Body: "移動", VposMs: 1000},
				{Body: "固定\n複数行", VposMs: 1000, Commands: []string{"ue"}},
			})
			r := ui.Rect{W: 320, H: 180}
			var d danmakuOverlay
			ms := int64(1100)
			view := ui.NewTester(func(c *ui.Context) { d.draw(c, r, cues, ms) }, 440, 260)
			if len(d.Active) != 2 || len(d.Measures) != 2 {
				t.Fatal("initial geometry was not measured")
			}
			scroll, fixed := measureKey(cues[0]), measureKey(cues[1])
			if scroll.Fixed || !fixed.Fixed {
				t.Fatal("fixture lacks distinct measurement modes")
			}
			want := d.Measures[scroll]
			// Leave both keys outside the seek replay window so misses cannot
			// silently repopulate the cache and hide an unnecessary measurement.
			ms = 20000
			view.Frame()
			if tc.changeScale {
				view.SetScale(1.5)
				view.SetScale(1)
			}
			r.W = 390
			if tc.changeHeight {
				r.H = 220
			}
			view.Frame()
			got, ok := d.Measures[scroll]
			if ok != tc.wantScroll || ok && want != got {
				t.Fatalf("moving geometry after resize: present %t, value %v", ok, got)
			}
			if _, ok := d.CachedMeasure(fixed); ok {
				t.Fatal("old fixed geometry accepted at a new width")
			}
			if len(d.Active) != 0 {
				t.Fatal("expired comments returned on resize")
			}
		})
	}
}

func TestDanmakuPrewarmsFixedTextAgainAtNewWidth(t *testing.T) {
	cues := makeDanmakuCues([]timedComment{
		{Body: strings.Repeat("固定の長い行", 12) + "\n短い行", VposMs: 2000, Commands: []string{"ue", "big"}},
	})
	var d danmakuOverlay
	r := ui.Rect{W: 220, H: 180}
	ms := int64(2000)
	view := ui.NewTester(func(c *ui.Context) { d.draw(c, r, cues, ms) }, 440, 260)
	key := measureKey(cues[0])
	old, ok := d.CachedMeasure(key)
	if !ok || !key.Fixed {
		t.Fatal("fixed text was not measured at the initial width")
	}
	ms, r.W = 100, 390
	view.Frame()
	if _, ok := d.CachedMeasure(key); ok {
		t.Fatal("stale fixed measurement accepted after resize")
	}
	d.prepareUpcoming(cues, ms, func() bool { return true })
	prepared, ok := d.Prewarm.Prepared[key]
	if !ok || prepared.FitWidth != r.W || prepared.FontSize <= old.FontSize {
		t.Fatalf("did not refit the upcoming lines: old %v, prepared %v", old, prepared)
	}
	ms = 2000
	view.Frame()
	if got, ok := d.CachedMeasure(key); !ok || got != prepared || len(d.Measures) != 1 || len(d.Prewarm.Prepared) != 0 {
		t.Fatal("fixed text did not replace its single cached value")
	}
}

func TestPrewarmResumesAfterCachedPrefixAndRechecksCanceledStart(t *testing.T) {
	cues := []danmaku.Cue{{Body: "one", Start: 20}, {Body: "two", Start: 30}, {Body: "three", Start: 40}}
	d := danmakuOverlay{Overlay: danmaku.Overlay{Width: 640, Height: 360, Measures: make(map[danmaku.MeasureKey]danmaku.Metrics)}}
	for _, cue := range cues {
		d.Measures[measureKey(cue)] = danmaku.Metrics{Width: 1, Height: 1}
	}
	start := &danmakuStartBatch{Entries: map[danmaku.MeasureKey]danmaku.Metrics{measureKey(cues[1]): {}}, ThroughMS: 40}
	delete(d.Measures, measureKey(cues[1]))
	allow := func() bool { return true }
	d.PrepareUpcoming(cues, 0, allow, start)
	if len(d.Prewarm.Prepared) != 0 {
		t.Fatal("measured a cue already covered at startup")
	}
	d.prepareUpcoming(cues, 0, allow)
	if _, ok := d.Prewarm.Prepared[measureKey(cues[1])]; !ok {
		t.Fatal("skipped canceled startup measurement")
	}
	d.prepareUpcoming(cues, 0, func() bool { t.Fatal("rescanned fully cached cues"); return false })
	d.Prewarm.Reset()
	d.prepareUpcoming(cues, 0, allow)
	if len(d.Prewarm.Prepared) != 1 {
		t.Fatal("reset failed to clear scan progress")
	}
}
