package main

import (
	"time"

	"github.com/sh4869221b/niconico-mygo-shared/danmaku"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

const (
	danmakuLookaheadMS      = 2500
	danmakuMeasuresPerFrame = 4
	danmakuPreparedLimit    = 96
	danmakuScanLimit        = 128
	danmakuMeasureBudget    = 350 * time.Microsecond
)

// Prepared dimensions are kept separate from the normal cache until the
// corresponding text is drawn. They are owned by the window's UI thread.
type danmakuPrewarm struct {
	scanned  int // first cue whose dimensions may still be missing
	scale    float32
	frame    time.Time
	revision uint64
	prepared map[danmaku.MeasureKey]danmaku.Metrics
}

func (p *danmakuPrewarm) reset() {
	clear(p.prepared)
	p.scanned = 0
	p.revision++
}

func (p *danmakuPrewarm) setScale(scale float32) bool {
	if p.scale == scale {
		return false
	}
	p.reset()
	p.scale = scale
	return true
}

func (d *danmakuOverlay) prepareFrame(r ui.Rect, scale float32, cues []danmaku.Cue, ms int64, frame time.Time, revision uint64) {
	d.prepareFrameWithStart(r, scale, cues, ms, frame, revision, nil)
}

func (d *danmakuOverlay) prepareFrameWithStart(r ui.Rect, scale float32, cues []danmaku.Cue, ms int64, frame time.Time, revision uint64, start *danmakuStartBatch) {
	p := &d.prewarm
	if revision != p.revision || frame == p.frame {
		return
	}
	p.frame = frame
	if scale != p.scale || d.width != r.W || d.height != r.H {
		p.reset()
		return
	}
	next := max(d.next, p.scanned)
	if next >= len(cues) || next >= d.next+danmakuScanLimit || len(p.prepared) >= danmakuPreparedLimit || cues[next].Start-ms > danmakuLookaheadMS {
		return
	}
	deadline := time.Now().Add(danmakuMeasureBudget)
	d.prepareUpcomingWithStart(cues, ms, func() bool { return time.Now().Before(deadline) }, start)
}

func (d *danmakuOverlay) prepareUpcoming(cues []danmaku.Cue, ms int64, withinBudget func() bool) {
	d.prepareUpcomingWithStart(cues, ms, withinBudget, nil)
}

func (d *danmakuOverlay) prepareUpcomingWithStart(cues []danmaku.Cue, ms int64, withinBudget func() bool, start *danmakuStartBatch) {
	if d.layoutDirty || d.last != ms {
		return
	}
	p := &d.prewarm
	p.scanned = max(d.next, p.scanned)
	for i, added := p.scanned, 0; i < min(len(cues), d.next+danmakuScanLimit) &&
		added < danmakuMeasuresPerFrame && len(p.prepared) < danmakuPreparedLimit; i++ {
		cue := cues[i]
		if cue.Start <= ms || cue.Start-ms > danmakuLookaheadMS || !withinBudget() {
			break
		}
		key := measureKey(cue)
		// Start metrics can be canceled before promotion. Only advance
		// past a contiguous prefix owned by the two viewport caches.
		if _, ok := start.lookup(cue, key); ok {
			continue
		}
		if i == p.scanned {
			p.scanned = i + 1
		}
		if _, ok := d.cachedMeasure(key); ok {
			continue
		}
		if _, ok := p.prepared[key]; ok {
			continue
		}
		if p.prepared == nil {
			p.prepared = make(map[danmaku.MeasureKey]danmaku.Metrics)
		}
		// Shaping cannot be interrupted. The time budget limits when another
		// measurement may start, and the count cap bounds each pass.
		p.prepared[key] = d.measureUncached(key)
		added++
	}
}
