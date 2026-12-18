package main

import (
	"fmt"
	"time"

	"github.com/sh4869221b/niconico-mygo-shared/density"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
	"github.com/sh4869221b/niconico-mygo-shared/playback"
)

// One cache per player, invalidated by filterCommentNG on every response
// and NG edit. Resizing only changes how the same time bins are painted.
func (n *nativePlayer) commentDensity(duration time.Duration) *density.Histogram {
	h := &n.heatmap
	if h.Duration != duration && duration > 0 {
		*h = density.Count(duration, density.Step(duration, 100), density.IncludeEnd, len(n.commentRows), func(i int) time.Duration {
			return time.Duration(n.allComments[n.commentRows[i]].VposMs) * time.Millisecond
		})
	}
	return h
}

func (n *nativePlayer) drawHeatmap(c *ui.Context, slider ui.Element, duration time.Duration) string {
	x, _, hover := slider.PointerPosition()
	if len(n.commentRows) == 0 {
		if !hover {
			return ""
		}
		switch {
		case n.commentsLoading || n.stagedComments != nil:
			return "コメントを読み込んでいます…"
		case n.commentsFailed:
			return "コメントを取得できませんでした。"
		case n.commentGeneration == 0 && n.allComments == nil && n.commentNotice == "":
			return "コメント未取得"
		default:
			return "表示対象のコメント 0件"
		}
	}
	h := n.commentDensity(duration)
	t := c.Theme()
	// ScrubSlider moves the knob across the content box, with half of
	// its width padded at each end. Extend the same hit target below it.
	inset := t.Space(2.5)
	rtl := c.Direction() == ui.RightToLeft
	slider.Height(t.Space(8)).Children(func() {
		ui.Box(c).Absolute().Left(inset).Right(inset).Bottom(0).Height(t.Space(2.5)).IgnoreInput(true).Draw(func(p *ui.Painter, r ui.Rect) {
			for i, count := range h.Counts {
				if count == 0 {
					continue
				}
				start, end := h.Interval(i)
				if rtl {
					start, end = duration-end, duration-start
				}
				left := r.W * float32(start) / float32(duration)
				right := r.W * float32(end) / float32(duration)
				height := 1 + (r.H-1)*float32(count)/float32(h.Peak)
				p.Fill(ui.Rect{X: r.X + left, Y: r.Y + r.H - height, W: right - left, H: height}, t.TextMuted, 0)
			}
		})
	})
	width := slider.Bounds().W - 2*inset
	if !hover || width <= 0 {
		return ""
	}
	fraction := float64(min(width, max(0, x-inset))) / float64(width)
	if rtl {
		fraction = 1 - fraction
	}
	i := min(int(fraction*float64(duration)/float64(h.Step)), len(h.Counts)-1)
	start, end := h.Interval(i)
	until := playback.FormatTime(end)
	if end%time.Second != 0 {
		until += fmt.Sprintf(".%03d", end.Milliseconds()%1000)
	}
	return fmt.Sprintf("取得済みコメント（NG除外） %s～%s  %d件", playback.FormatTime(start), until, h.Counts[i])
}
