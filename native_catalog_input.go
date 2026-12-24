package main

import "github.com/sh4869221b/niconico-mygo-shared/mygo/ui"

type thumbnailPress struct {
	x, y     float32
	canceled bool
}

func (press *thumbnailPress) input(ev ui.InputEvent) bool {
	switch ev.Kind {
	case ui.InputPointerDown:
		if ev.Button == 0 {
			*press = thumbnailPress{x: ev.X, y: ev.Y, canceled: ev.Clicks > 1}
		}
	case ui.InputPointerMove, ui.InputPointerUp:
		if ev.Button == 0 {
			dx, dy := ev.X-press.x, ev.Y-press.y
			press.canceled = press.canceled || ev.Canceled || dx*dx+dy*dy > 36
		}
	case ui.InputScroll:
		press.canceled = true
	case ui.InputKeyDown:
		press.canceled = false
	}
	return false
}

