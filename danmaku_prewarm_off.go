//go:build !mygo_danmaku_prewarm

package main

import (
	"github.com/egoist/mygo/ui"
	"time"
)

const danmakuPrewarmEnabled = false

type danmakuPrewarm struct{}

func (*danmakuPrewarm) reset()                                                        {}
func (*danmakuPrewarm) take(commentMeasureKey) (commentMeasure, bool)                 { return commentMeasure{}, false }
func (*danmakuOverlay) prewarmFrame(ui.Rect, float32, []danmakuCue, int64, time.Time) {}

func (*danmakuPrewarm) beforeDraw(*ui.Context) {}
