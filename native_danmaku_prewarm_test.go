package main

import (
	"bytes"
	"reflect"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestDanmakuPrewarmKeepsRenderedFrames(t *testing.T) {
	cues := benchmarkCues(true, true)
	var control, candidate danmakuOverlay
	rect := ui.Rect{W: 320, H: 180}
	var ms, viewFrame int64
	makeView := func(d *danmakuOverlay, prepare bool) *ui.Tester {
		return ui.NewTester(func(c *ui.Context) {
			box := ui.Box(c).Size(rect.W, rect.H)
			d.draw(c, rect, cues, ms)
			if prepare {
				revision := d.prewarm.revision
				box.DrawOver(func(p *ui.Painter, r ui.Rect) {
					d.prepareFrame(r, p.Scale(), cues, ms, time.UnixMilli(viewFrame), revision)
				})
			}
		}, 450, 300)
	}
	a, b := makeView(&control, false), makeView(&candidate, true)
	preparedInPaint := false
	for i, at := range []int64{0, 16, 32, 50, 66, 83, 100, 150, 200, 800, 3000, 100, 125, 150, 200, 225, 250} {
		ms, viewFrame = at, int64(i)
		switch i {
		case 9:
			rect.W = 380
		case 10:
			a.SetScale(1.5)
			b.SetScale(1.5)
		case 15:
			cues = cues[50:]
			control.cuesChanged, candidate.cuesChanged = true, true
		}
		a.Frame()
		b.Frame()
		if !reflect.DeepEqual(control.active, candidate.active) ||
			!bytes.Equal(a.Image().Pix, b.Image().Pix) {
			t.Fatalf("render differs at frame %d, %d ms", i, at)
		}
		preparedInPaint = preparedInPaint || len(candidate.prewarm.prepared) > 0
	}
	if !preparedInPaint {
		t.Fatal("the real headless paint hook did not prepare any dimensions")
	}
}

func pendingDanmaku(t *testing.T, n *nativePlayer) ([]danmakuCue, ui.Rect, uint64) {
	t.Helper()
	cues := benchmarkCues(false, true)
	for i := range cues {
		cues[i].start += 1100
	}
	rect := ui.Rect{W: 320, H: 180}
	n.danmaku.width, n.danmaku.height = rect.W, rect.H
	n.danmaku.prewarm.setScale(1)
	n.danmaku.prepareUpcoming(cues, 0, func() bool { return true })
	if len(n.danmaku.prewarm.prepared) != danmakuMeasuresPerFrame {
		t.Fatal("test setup did not prepare the upcoming frame")
	}
	return cues, rect, n.danmaku.prewarm.revision
}

func TestDanmakuInvalidationDiscardsPendingPaint(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*nativePlayer)
	}{
		{"seek", func(n *nativePlayer) { n.seek(time.Second, "test") }},
		{"NG edit", func(n *nativePlayer) { n.applyCommentNG(nil) }},
		{"display setting", func(n *nativePlayer) { (&browser{}).applyNativeDisplay(n, true) }},
		{"video switch", func(n *nativePlayer) { (&playerWindow{native: n}).stopNative() }},
		{"DPI change", func(n *nativePlayer) { n.danmaku.prewarm.setScale(1.5) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := newNativeAttempt(screenRoute{}, 0, false, func() {})
			cues, rect, oldRevision := pendingDanmaku(t, n)
			tc.change(n)
			n.danmaku.prepareFrame(rect, 1, cues, 0, time.UnixMilli(16), oldRevision)
			if len(n.danmaku.prewarm.prepared) != 0 {
				t.Fatal("stale paint retained or repopulated prepared dimensions")
			}
		})
	}
}

func TestDanmakuPrewarmBudgets(t *testing.T) {
	n := &nativePlayer{}
	cues, rect, _ := pendingDanmaku(t, n)
	d := &n.danmaku
	d.prewarm.reset()
	visited := 0
	d.prepareUpcoming(cues, 0, func() bool {
		ok := visited == 0
		visited++
		return ok
	})
	if len(d.prewarm.prepared) != 1 {
		t.Fatal("another measurement started after the deadline")
	}

	d.prewarm.reset()
	for range 50 {
		d.prepareUpcoming(cues, 0, func() bool { return true })
	}
	if len(d.prewarm.prepared) != danmakuPreparedLimit {
		t.Fatal("prepared cache limit was not applied")
	}

	d.prewarm.reset()
	for i := range cues {
		cues[i].start = 100 + int64(i)
	}
	d.measures = make(map[commentMeasureKey]commentMeasure)
	for _, cue := range cues[:danmakuScanLimit] {
		d.measures[cue.measureKey()] = commentMeasure{}
	}
	visited = 0
	d.prepareUpcoming(cues, 0, func() bool {
		visited++
		return true
	})
	if visited != danmakuScanLimit || len(d.prewarm.prepared) != 0 {
		t.Fatal("cache hits exceeded the lookahead scan limit")
	}

	for i := 200; i < len(cues); i++ {
		cues[i].start += danmakuLookaheadMS
	}
	d.next = 200
	d.prepareUpcoming(cues, 0, func() bool { return true })
	if len(d.prewarm.prepared) != 0 {
		t.Fatal("measured outside the media-time horizon")
	}

	d.next = 0
	revision := d.prewarm.revision
	d.prepareFrame(ui.Rect{W: rect.W + 20, H: rect.H}, 1, cues, 0, time.UnixMilli(16), d.prewarm.revision)
	if len(d.prewarm.prepared) != 0 || revision == d.prewarm.revision {
		t.Fatal("prepared against a stale video rectangle")
	}
}
