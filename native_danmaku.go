package main

import (
	"github.com/sh4869221b/niconico-mygo-shared/danmaku"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

func makeDanmakuCues(comments []timedComment) []danmaku.Cue {
	return danmaku.Cues(comments, func(row *timedComment) (string, int64, []string) {
		return row.Body, row.VposMs, row.Commands
	})
}

type danmakuOverlay struct{ danmaku.Overlay }

func (d *danmakuOverlay) setFontSize(size danmakuFontSize) { d.SetFontSize(int(size)) }

func measureKey(c danmaku.Cue) danmaku.MeasureKey { return c.MeasureKey() }

type danmakuExtent func(string, ui.Font, float32, bool) (float32, float32)

func measureDanmaku(key danmaku.MeasureKey, viewWidth, viewHeight float32, fontSize danmakuFontSize, extent danmakuExtent) danmaku.Metrics {
	return danmaku.Measure(key, viewWidth, viewHeight, int(fontSize), extent)
}
