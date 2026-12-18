package main

import (
	"cmp"
	"slices"
	"unicode/utf8"

	"github.com/sh4869221b/niconico-mygo-shared/danmaku"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

func makeDanmakuCues(comments []timedComment) []danmaku.Cue {
	return danmaku.Cues(comments, func(row *timedComment) (string, int64, []string) {
		return row.Body, row.VposMs, row.Commands
	})
}

type commentBox struct {
	start, end    int64
	width, height float32
	y             float32
	row           uint16 // original row, stable across NG edits
}

func (c commentBox) x(at int64, areaWidth float32) float32 {
	return areaWidth - (areaWidth+c.width)*float32(at-c.start)/float32(c.end-c.start)
}

// A placed box occupies adjacent rows. Remember when its trailing edge
// clears the entrance gap and where that edge ends. A resize resets
// every row, so the viewport is constant over the lifetime of a span.
type laneSpan struct {
	entered, end int64
	tail         float32
	skip         uint16 // preceding rows of this same span (at most 119)
}

func (c commentBox) enteredAt(width, gap float32) int64 {
	// The first check only depends on the box already in a row.
	// Estimate the crossing time, then use the original float32
	// positions at whole milliseconds on both sides of it.
	duration := float32(c.end - c.start)
	at := c.start + int64(min(duration, (c.width+gap)*duration/(width+c.width)))
	for at < c.end && c.x(at, width)+c.width+gap > width {
		at++
	}
	for at > c.start && c.x(at-1, width)+c.width+gap <= width {
		at--
	}
	return at
}

type commentLanes struct {
	rowHeight float32
	rows      [3][]laneSpan
	overflow  [3]int
}

func (l *commentLanes) reset(height float32) {
	l.rowHeight = max(2, height/120)
	n := max(1, int(height/l.rowHeight))
	for i := range l.rows {
		l.rows[i] = slices.Grow(l.rows[i][:0], n)[:n]
		clear(l.rows[i])
	}
	l.overflow = [3]int{}
}

func (l *commentLanes) place(c commentBox, pos danmaku.Position, width, height float32) float32 {
	rows := l.rows[pos]
	slots := min(len(rows), max(1, int((c.height+2+l.rowHeight-0.001)/l.rowHeight)))
	gap := max(4, height/30)
	conflicts := func(previous *laneSpan) bool {
		if previous.end <= c.start {
			return false
		}
		// Relative motion is linear. Test the gap at both endpoints
		// to rule out catching the preceding comment.
		return pos != danmaku.Scroll || c.start < previous.entered || previous.tail > c.x(previous.end, width)
	}
	// A conflict at row k rules out every candidate starting from first
	// through k. Check the far end first so a full lane takes one probe.
search:
	for first := 0; first+slots <= len(rows); {
		end := first + slots
		for k := end - 1; k >= first; k -= 1 + int(rows[k].skip) {
			if conflicts(&rows[k]) {
				first = k + 1
				continue search
			}
		}
		span := laneSpan{end: c.end}
		if pos == danmaku.Scroll {
			span.entered = c.enteredAt(width, gap)
			span.tail = c.x(c.end, width) + c.width + gap
		}
		// Cutting through an old span leaves a suffix. Its backward
		// skips must stop at the new boundary. The prefix is unchanged.
		for i := end; i < len(rows) && int(rows[i].skip) > i-end; i++ {
			rows[i].skip = uint16(i - end)
		}
		for i := first; i < end; i++ {
			span.skip = uint16(i - first)
			rows[i] = span
		}
		y := float32(first) * l.rowHeight
		if pos == danmaku.Bottom {
			y = height - c.height - y
		}
		return max(0, y)
	}
	// Under saturation, preserve the stream and distribute unavoidable overlaps
	// across the visible area rather than dropping all comments past a fixed count.
	alternatives := max(1, len(rows)/slots)
	offset := float32((l.overflow[pos]%alternatives)*slots) * l.rowHeight
	l.overflow[pos]++
	if pos == danmaku.Bottom {
		offset = height - c.height - offset
	}
	return max(0, offset)
}

type drawnComment struct {
	commentBox
	body     string
	fontSize float32
	style    danmaku.Style
}

type danmakuOverlay struct {
	width, height float32
	fontSize      danmakuFontSize
	// The last video time and next comment allow incremental playback. On a seek,
	// prime the lanes from earlier comments instead of depending on wall-clock time.
	last          int64
	nextExpiry    int64
	next          int
	lanes         commentLanes
	glyphEstimate int
	active        []drawnComment
	layouts       []ui.LabelLayout // same order and lifetime as active
	measures      map[danmaku.MeasureKey]danmaku.Metrics
	labels        ui.TextLabels
	drawLabels    func(*ui.Painter, ui.Rect)
	// A DPI transition can precede the resize notification. Preserve the
	// current lanes until geometry changes, then discard the old dimensions.
	metricsScaleChanged bool
	layoutDirty         bool
	prewarm             danmakuPrewarm
}

func (d *danmakuOverlay) invalidateLayout() {
	clear(d.layouts)
	d.rebuildLanes()
}

func (d *danmakuOverlay) rebuildLanes() {
	d.prewarm.reset()
	d.layoutDirty = true
}

func (d *danmakuOverlay) setFontSize(size danmakuFontSize) {
	if d.fontSize.effective() == size.effective() {
		return
	}
	d.fontSize = size
	clear(d.measures)
	d.invalidateLayout()
}

func (d *danmakuOverlay) draw(ctx *ui.Context, r ui.Rect, comments []danmaku.Cue, ms int64) {
	d.drawWithStartMetrics(ctx, r, comments, ms, nil)
}

func (d *danmakuOverlay) drawWithStartMetrics(ctx *ui.Context, r ui.Rect, comments []danmaku.Cue, ms int64, start *danmakuStartBatch) {
	if r.W < 10 || r.H < 30 {
		return
	}
	d.labels = ctx.TextLabels()
	if d.prewarm.setScale(ctx.RenderScale()) {
		d.metricsScaleChanged = true
	}
	resized := d.width != r.W || d.height != r.H
	if resized {
		if d.height != r.H || d.metricsScaleChanged {
			clear(d.measures)
		}
		d.metricsScaleChanged = false
	}
	var held []ui.LabelLayout
	if resized || d.layoutDirty || ms < d.last || ms-d.last >= danmaku.ScrollLifetime {
		d.prewarm.reset()
		d.layoutDirty = false
		// Smaller bursts usually fit in the shared text cache. Avoid a
		// separate row index for ordinary seeks and font changes.
		if d.height == r.H && len(d.active) >= 1024 {
			held = d.liveLayouts(ms)
		}
		d.width, d.height = r.W, r.H
		d.lanes.reset(r.H)
		clear(d.active)
		clear(d.layouts)
		d.layouts = d.layouts[:0]
		d.active = d.active[:0]
		d.next, _ = slices.BinarySearchFunc(comments, ms-2*danmaku.ScrollLifetime, func(c danmaku.Cue, t int64) int {
			return cmp.Compare(c.Start, t)
		})
	}
	d.last = ms
	// Most frames expire nothing. Only compact the active slice when a
	// comment actually ends, keeping the draw order of simultaneous cues.
	if len(d.active) != 0 && ms >= d.nextExpiry {
		active := d.active[:0]
		for i := range d.active {
			item := &d.active[i]
			if item.end > ms {
				if len(active) == 0 || item.end < d.nextExpiry {
					d.nextExpiry = item.end
				}
				d.layouts[len(active)] = d.layouts[i]
				active = append(active, *item)
			}
		}
		clear(d.active[len(active):])
		clear(d.layouts[len(active):])
		d.layouts = d.layouts[:len(active)]
		d.active = active
	}
	d.glyphEstimate = d.reserveBurst(comments[d.next:], ms)
	for d.next < len(comments) && comments[d.next].Start <= ms {
		c := comments[d.next]
		d.next++
		style := c.Style
		m, layout := d.measureWithStart(c, start)
		width, height := m.Width, m.Height
		if width <= 0 || height <= 0 {
			continue
		}
		box := commentBox{row: c.Row, start: c.Start, end: c.End, width: width, height: height}
		box.y = d.lanes.place(box, style.Position, r.W, r.H)
		if c.End > ms {
			if len(d.active) == 0 || c.End < d.nextExpiry {
				d.nextExpiry = c.End
			}
			d.active = append(d.active, drawnComment{box, c.Body, m.FontSize, style})
			if int(c.Row) < len(held) && layout == (ui.LabelLayout{}) {
				layout = held[c.Row]
			}
			d.layouts = append(d.layouts, layout)
		}
	}
	if len(d.active) == 0 {
		return
	}
	// The overlay is hidden from hit testing and accessibility. Paint the
	// positioned labels as a group without building one UI node per cue.
	if d.drawLabels == nil {
		d.drawLabels = d.paint
	}
	ui.Box(ctx).Absolute().Left(r.X).Top(r.Y).Size(r.W, r.H).IgnoreInput(true).AccessHidden(true).Draw(d.drawLabels)
}

// Shared text cache eviction can otherwise reshape a whole large burst
// on a small seek or NG edit. Carry only the layouts still alive at ms
// into this rebuild. Coordinates and lanes are always calculated anew.
func (d *danmakuOverlay) liveLayouts(ms int64) []ui.LabelLayout {
	maxRow := -1
	for i := range d.active {
		c := &d.active[i]
		if c.start <= ms && ms < c.end && d.layouts[i] != (ui.LabelLayout{}) {
			maxRow = max(maxRow, int(c.row))
		}
	}
	if maxRow < 0 {
		return nil
	}
	held := make([]ui.LabelLayout, maxRow+1)
	for i := range d.active {
		c := &d.active[i]
		if c.start <= ms && ms < c.end && int(c.row) < len(held) {
			held[c.row] = d.layouts[i]
		}
	}
	return held
}

// reserveBurst avoids repeated growth and copying when a frame admits
// many labels at once. Each rune can contribute both stroke and fill.
// Limit the hint for long, mostly clipped lines. Painting grows normally
// if more glyphs are needed.
func (d *danmakuOverlay) reserveBurst(pending []danmaku.Cue, ms int64) int {
	const batch = 64
	if len(pending) < batch || pending[batch-1].Start > ms {
		return 0
	}
	count, glyphs := 0, 0
	for i := range pending {
		c := &pending[i]
		if c.Start > ms {
			break
		}
		if c.End > ms {
			count++
			glyphs += 2 * min(24, utf8.RuneCountInString(c.Body))
		}
	}
	d.active = slices.Grow(d.active, count)
	d.layouts = slices.Grow(d.layouts, count)
	return glyphs
}

func (d *danmakuOverlay) paint(p *ui.Painter, bounds ui.Rect) {
	p.Clip(bounds, 0, func() { d.paintLabels(p, bounds) })
}

func (d *danmakuOverlay) paintLabels(p *ui.Painter, r ui.Rect) {
	labels := d.labels.Painter(p)
	labels.ReserveGlyphs(d.glyphEstimate)
	stroke := 2 * max(1, r.H/280)
	dark, light := ui.NewTextStroke(stroke, ui.RGB(0, 0, 0)), ui.NewTextStroke(stroke, ui.RGB(255, 255, 255))
	font := danmaku.Font(0)
	for i := range d.active {
		item := &d.active[i]
		fixed := item.style.Position != danmaku.Scroll
		x := (r.W - item.width) / 2
		if !fixed {
			x = item.x(d.last, r.W)
		}
		if x >= r.W || x+item.width <= 0 {
			continue
		}
		rgb := item.style.RGB
		color := ui.RGB(uint8(rgb>>16), uint8(rgb>>8), uint8(rgb))
		border := dark
		if rgb == 0 {
			border = light
		}
		font.Size = item.fontSize
		box := ui.Rect{X: r.X + x, Y: r.Y + item.y, W: item.width + danmaku.LabelWidthAllowance, H: item.height}
		labels.Draw(&d.layouts[i], box, item.body, font, color, border, fixed)
	}
}

// The same text, size and alignment share metrics within a video viewport.
// Cache only numeric geometry for the whole video. Shaped layouts
// live with the active labels above.
func measureKey(c danmaku.Cue) danmaku.MeasureKey {
	return danmaku.MeasureKey{Body: c.Body, Size: c.Style.Size, Fixed: c.Style.Position != danmaku.Scroll}
}

// Moving text depends only on the height. Fixed text can shrink or align
// multiple lines to the available width. Keep at most one value per key.
func (d *danmakuOverlay) cachedMeasure(key danmaku.MeasureKey) (danmaku.Metrics, bool) {
	m, ok := d.measures[key]
	return m, ok && (!key.Fixed || m.FitWidth == d.width)
}

func (d *danmakuOverlay) measure(c danmaku.Cue) danmaku.Metrics {
	m, _ := d.measureWithStart(c, nil)
	return m
}

func (d *danmakuOverlay) measureWithStart(c danmaku.Cue, start *danmakuStartBatch) (danmaku.Metrics, ui.LabelLayout) {
	var layout ui.LabelLayout
	key := measureKey(c)
	if m, ok := d.cachedMeasure(key); ok {
		if _, ok := start.lookup(c, key); ok {
			delete(start.entries, key)
		}
		return m, layout
	}
	m, prepared := start.lookup(c, key)
	if prepared {
		delete(start.entries, key)
		delete(d.prewarm.prepared, key)
	} else if m, prepared = d.prewarm.prepared[key]; prepared {
		delete(d.prewarm.prepared, key)
	} else {
		layout = d.labels.NewLayout()
		m = measureDanmaku(key, d.width, d.height, d.fontSize, layout.Extent)
	}
	// The player owns one cue list (at most 15,000 comments).
	if d.measures == nil {
		d.measures = make(map[danmaku.MeasureKey]danmaku.Metrics)
	}
	d.measures[key] = m
	return m, layout
}

func (d *danmakuOverlay) measureUncached(key danmaku.MeasureKey) danmaku.Metrics {
	return measureDanmaku(key, d.width, d.height, d.fontSize, d.labels.Extent)
}

type danmakuExtent func(string, ui.Font, float32, bool) (float32, float32)

func measureDanmaku(key danmaku.MeasureKey, viewWidth, viewHeight float32, fontSize danmakuFontSize, extent danmakuExtent) danmaku.Metrics {
	return danmaku.Measure(key, viewWidth, viewHeight, int(fontSize), extent)
}

func sharedDanmakuExtent(body string, font ui.Font, width float32, centered bool) (float32, float32) {
	return ui.MeasureTextExtent(body, font, width, centered)
}
