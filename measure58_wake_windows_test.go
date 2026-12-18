//go:build mygo_measure58

package main

import (
	"time"

	"github.com/sh4869221b/niconico-mygo-shared/mygo"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

const wakeControlDelay58 = 20 * time.Second
const wakeObserveFor58 = 24 * time.Second

// Owned by the measurement window's UI thread. The neutral redraw timer
// verifies the trial is still current after reaching that thread.
type wakeMeasurement58 struct {
	mode     string
	win      *mygo.Window
	stream   *ui.VideoPlayer
	mark     func(string)
	released time.Time
	timer    *time.Timer
}

func (w *wakeMeasurement58) release(at time.Time) {
	if w.mode == "" || w.mode == "resume" {
		return
	}
	w.released = at
	if w.mode == "redraw" {
		w.timer = time.AfterFunc(time.Until(at.Add(wakeControlDelay58)), func() {
			mygo.RunOnMain(func() {
				if w.released == at && w.stream.Paused() && w.stream.Err() == nil {
					w.mark("wake-neutral-request")
					w.win.Invalidate()
				}
			})
		})
	}
}

func (w *wakeMeasurement58) stop() {
	if w.timer != nil {
		w.timer.Stop()
		w.timer = nil
	}
	w.released = time.Time{}
}
