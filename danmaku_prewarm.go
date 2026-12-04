//go:build mygo_danmaku_prewarm

package main

import (
	"os"
	"time"

	"github.com/egoist/mygo/mfstage"
	"github.com/egoist/mygo/ui"
)

var danmakuPrewarmEnabled = os.Getenv("MYGO_DANMAKU_PREWARM") == "1"

const (
	prewarmHorizonMS = 2500
	prewarmCount     = 4
	prewarmEntries   = 64
	prewarmScan      = 128
	prewarmTime      = 350 * time.Microsecond
)

type danmakuPrewarm struct {
	scale  float32
	frame  time.Time
	values map[commentMeasureKey]commentMeasure
}

func (p *danmakuPrewarm) reset() { clear(p.values) }

func (p *danmakuPrewarm) take(key commentMeasureKey) (commentMeasure, bool) {
	if !danmakuPrewarmEnabled {
		return commentMeasure{}, false
	}
	m, ok := p.values[key]
	delete(p.values, key)
	return m, ok
}

func (p *danmakuPrewarm) beforeDraw(c *ui.Context) {
	if danmakuPrewarmEnabled && p.scale != c.PrewarmTextScale() {
		p.reset()
	}
}

func (d *danmakuOverlay) prewarmFrame(r ui.Rect, scale float32, cues []danmakuCue, ms int64, frame time.Time) {
	if frame == d.prewarm.frame {
		return
	}
	d.prewarm.frame = frame
	if d.prewarm.scale != scale || d.width != r.W || d.height != r.H {
		d.prewarm.reset()
		d.prewarm.scale = scale
		return
	}
	d.prewarmUpcoming(cues, ms, time.Now().Add(prewarmTime), time.Now, d.measureUncached)
}

func (d *danmakuOverlay) prewarmUpcoming(cues []danmakuCue, ms int64, deadline time.Time, now func() time.Time, measure func(danmakuCue, commentMeasureKey) commentMeasure) {
	if d.last != ms || d.cuesChanged || d.next >= len(cues) {
		return
	}
	span := mfstage.Begin(mfstage.CommentPrewarm)
	defer span.End(0)
	added := 0
	defer func() { mfstage.CommentPrepared(ms, added) }()
	for i := d.next; i < min(len(cues), d.next+prewarmScan) && added < prewarmCount && len(d.prewarm.values) < prewarmEntries; i++ {
		cue := cues[i]
		if cue.start <= ms || cue.start-ms > prewarmHorizonMS || !now().Before(deadline) {
			return
		}
		key := commentMeasureKey{cue.body, cue.style.size, cue.style.position != scrollComment}
		if _, ok := d.measures[key]; ok {
			continue
		}
		if _, ok := d.prewarm.values[key]; ok {
			continue
		}
		if d.prewarm.values == nil {
			d.prewarm.values = make(map[commentMeasureKey]commentMeasure)
		}
		d.prewarm.values[key] = measure(cue, key)
		added++
	}
}
