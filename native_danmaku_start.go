package main

import (
	"slices"
	"sync/atomic"
	"time"

	"github.com/sh4869221b/niconico-mygo-shared/danmaku"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
	"github.com/sh4869221b/niconico-mygo-shared/playback"
)

const (
	startMetricsMin    = 8
	startMetricsLimit  = 128
	startMetricsScan   = 256
	startMetricsBudget = 220 * time.Millisecond
	startMetricsWindow = 180 * time.Millisecond
	startGateMin       = 32
	startGateLimit     = 900 * time.Millisecond
	startGateStall     = 55 * time.Millisecond
)

// At most one batch, even when a closed window's last native shaping call
// has not returned. The player never waits for a slot.
var startMetricsWorker = make(chan struct{}, 1)

type danmakuStartView struct {
	width, height, scale    float32
	videoWidth, videoHeight int
	font                    danmakuFontSize
}

func startView(r ui.Rect, vw, vh int, scale float32, font danmakuFontSize) danmakuStartView {
	videoW, videoH := vw, vh
	if vw <= 0 || vh <= 0 {
		vw, vh = 1280, 720
		videoW, videoH = 0, 0
	}
	bounds := danmaku.Bounds(r, playback.VideoBounds(r, vw, vh))
	return danmakuStartView{bounds.W, bounds.H, scale, videoW, videoH, font.effective()}
}

func (s danmakuStartView) matches(actual danmakuStartView) bool {
	if s.videoWidth == 0 {
		s.videoWidth, s.videoHeight = actual.videoWidth, actual.videoHeight
	}
	return actual.videoWidth > 0 && s == actual
}

type danmakuStartItem struct {
	key    danmaku.MeasureKey
	extent danmaku.Metrics
}

type danmakuStartWork struct {
	view       danmakuStartView
	target     time.Duration
	generation uint64
	source     *nativeCommentData
	cancelled  atomic.Bool
	finished   atomic.Bool
	total      int32
	started    time.Time
	progressAt atomic.Int64
	// The worker publishes a prefix of immutable items. The UI never waits
	// for completion and can consume a partial batch.
	published atomic.Int32
	items     [startMetricsLimit]danmakuStartItem

	// Only the UI thread owns the adopted batch and the playback position.
	batch *danmakuStartBatch
	last  time.Duration
}

type danmakuStartBatch struct {
	entries   map[danmaku.MeasureKey]danmaku.Metrics
	throughMS int64
}

func (b *danmakuStartBatch) lookup(cue danmaku.Cue, key danmaku.MeasureKey) (danmaku.Metrics, bool) {
	if b == nil || cue.Start > b.throughMS {
		return danmaku.Metrics{}, false
	}
	m, ok := b.entries[key]
	return m, ok
}

func startMeasureKeys(cues []danmaku.Cue, target time.Duration, blocked func(uint16) bool) []danmaku.MeasureKey {
	at := target.Milliseconds()
	first, _ := slices.BinarySearchFunc(cues, at-danmaku.ScrollLifetime, func(c danmaku.Cue, start int64) int {
		switch {
		case c.Start < start:
			return -1
		case c.Start > start:
			return 1
		}
		return 0
	})
	var keys []danmaku.MeasureKey
	seen := make(map[danmaku.MeasureKey]struct{})
	for _, cue := range cues[first:min(first+startMetricsScan, len(cues))] {
		if cue.Start > at+startMetricsWindow.Milliseconds() || len(keys) == startMetricsLimit {
			break
		}
		if cue.End <= at || len(cue.Body) > 1024 || blocked != nil && blocked(cue.Row) {
			continue
		}
		key := measureKey(cue)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		keys = append(keys, key)
	}
	return keys
}

func (w *danmakuStartWork) run(keys []danmaku.MeasureKey, extent danmakuExtent, withinBudget func() bool) {
	for _, key := range keys {
		if w.cancelled.Load() || !withinBudget() {
			return
		}
		m := measureDanmaku(key, w.view.width, w.view.height, w.view.font, extent)
		if w.cancelled.Load() {
			return
		}
		if m.Width > 0 && m.Width < 1e6 && m.Height > 0 && m.Height < 1e6 {
			i := w.published.Load()
			w.items[i] = danmakuStartItem{key, m}
			w.progressAt.Store(int64(time.Since(w.started)))
			if w.published.Add(1) == startMetricsLimit {
				return
			}
		}
	}
}

func (n *nativePlayer) cancelStartMetrics() {
	if w := n.startMetrics; w != nil {
		w.cancelled.Store(true)
		n.startMetrics = nil
	}
}

func (n *nativePlayer) prepareStartMetrics(view danmakuStartView, blocked map[commentAuthor]bool) {
	if w := n.startMetrics; w != nil && (w.view.width != view.width || w.view.height != view.height || w.view.scale != view.scale || w.view.font != view.font ||
		w.view.videoWidth != 0 && view.videoWidth != 0 && w.view != view) {
		n.cancelStartMetrics()
	}
	data := n.stagedComments
	if !n.startMetricsAllowed || n.startMetricsTried || !n.showComments || data == nil || len(data.cues) < startMetricsMin ||
		view.width < 10 || view.height < 30 || !ui.CanMeasureSystemTextApart() {
		return
	}
	n.startMetricsTried = true
	keys := startMeasureKeys(data.cues, n.startTarget, func(i uint16) bool {
		return len(blocked) != 0 && blocked[data.rows[i].author]
	})
	if len(keys) < startMetricsMin {
		return
	}
	select {
	case startMetricsWorker <- struct{}{}:
	default:
		return
	}
	w := &danmakuStartWork{view: view, target: n.startTarget, generation: n.commentGeneration, source: data,
		total: int32(len(keys)), started: time.Now()}
	n.startMetrics = w
	go func() {
		defer func() { <-startMetricsWorker }()
		defer w.finished.Store(true)
		deadline := w.started.Add(startMetricsBudget)
		if w.cancelled.Load() {
			return
		}
		extent, close := ui.MeasureSystemTextApart()
		if extent == nil {
			return
		}
		defer close()
		w.run(keys, extent, func() bool { return time.Now().Before(deadline) })
		w.finished.Store(true)
	}()
}

func (n *nativePlayer) useStartMetrics(view danmakuStartView, current time.Duration) *danmakuStartBatch {
	w := n.startMetrics
	if w == nil {
		return nil
	}
	if w.batch == nil && (view.width < 10 || view.height < 30) {
		return nil // The first drawable viewport is still unknown.
	}
	if !w.reusable(view, n.commentGeneration, n.startTarget, current) {
		n.cancelStartMetrics()
		return nil
	}
	end := w.target + startMetricsWindow
	if w.batch == nil {
		// Only transfer the already-published prefix, then stop the worker.
		// Later frames use the UI's batch without checking the worker again.
		entries := w.snapshot()
		if len(entries) == 0 {
			n.cancelStartMetrics()
			return nil
		}
		w.batch = &danmakuStartBatch{entries: entries, throughMS: end.Milliseconds()}
		w.cancelled.Store(true)
	}
	w.last = current
	if current > end {
		// The first frame after the boundary may be the first to reach
		// the last cue in the batch. Keep it for this draw only.
		n.cancelStartMetrics()
	}
	return w.batch
}

func (w *danmakuStartWork) reusable(view danmakuStartView, generation uint64, target, current time.Duration) bool {
	if !w.view.matches(view) || w.generation != generation || w.target != target {
		return false
	}
	if w.batch != nil {
		return w.last <= target+startMetricsWindow && current >= w.last && current-w.last <= startMetricsWindow
	}
	return !w.cancelled.Load() && current >= target-startMetricsWindow && current <= target+startMetricsWindow
}

func (w *danmakuStartWork) snapshot() map[danmaku.MeasureKey]danmaku.Metrics {
	count := w.published.Load()
	if count == 0 || w.cancelled.Load() {
		return nil
	}
	out := make(map[danmaku.MeasureKey]danmaku.Metrics, count)
	for _, item := range w.items[:count] {
		out[item.key] = item.extent
	}
	return out
}

// The video engine opens the gate permanently on its first false result.
// The deadline measures extra wait from the first ready video picture.
type danmakuStartGate struct{ deadline time.Time }

func (g *danmakuStartGate) hold(now time.Time, age time.Duration, ready, total int32, finished bool) bool {
	if finished || total < startGateMin || ready <= 0 || ready >= total || age < 0 || age >= startGateStall {
		return false
	}
	if g.deadline.IsZero() {
		g.deadline = now.Add(startGateLimit)
	}
	return now.Before(g.deadline)
}

func (n *nativePlayer) holdStartPicture(width, height int) bool {
	w := n.startMetrics
	if w == nil || n.startTarget != 0 || n.pauseRequested || !n.showComments ||
		n.stagedComments != w.source || !n.stream.Playing() || !ui.CanMeasureSystemTextApart() {
		return false
	}
	actual := startView(n.startViewport, width, height, w.view.scale, n.danmaku.fontSize)
	if !w.reusable(actual, n.commentGeneration, n.startTarget, n.startTarget) {
		return false
	}
	now := time.Now()
	return n.startGate.hold(now, now.Sub(w.started)-time.Duration(w.progressAt.Load()),
		w.published.Load(), w.total, w.finished.Load())
}
