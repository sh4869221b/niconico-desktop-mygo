//go:build mygo_measure58

package main

import (
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// All fields belong to the measurement window's UI thread. Timer callbacks
// recheck their request on that thread before invalidating the window.
type wakeMeasurement58 struct {
	mode                    string
	win                     *mygo.Window
	stream                  *ui.VideoPlayer
	mark                    func(string, *pausedSeekWake58)
	released                time.Time
	redrawTimer, retryTimer *time.Timer
	current                 *pausedSeekWake58
}

func (w *wakeMeasurement58) release(at time.Time) {
	if w.mode == "" {
		return
	}
	w.released = at
	if w.mode == "retry" && w.current != nil {
		w.scheduleRetry(w.current)
	}
	if w.mode != "redraw" {
		return
	}
	w.redrawTimer = time.AfterFunc(time.Until(at.Add(wakeControlDelay58)), func() {
		mygo.RunOnMain(func() {
			if w.released == at && w.stream.Paused() && w.stream.Err() == nil {
				w.mark("wake-neutral-request", nil)
				w.win.Invalidate()
			}
		})
	})
}

func (w *wakeMeasurement58) observe(event map[string]any) {
	if w.mode != "retry" {
		return
	}
	switch event["event"] {
	case "mf-seek":
		w.cancelRetry()
		if event["hresult"] == uint32(0) && w.stream.Paused() {
			w.current = &pausedSeekWake58{
				engine: event["engine_id"].(uint64), issued: event["issued_seek"].(uint64),
				target: event["target_ns"].(int64), until: time.Now().Add(wakeControlDelay58),
			}
		}
	case "mf-playback-command":
		if event["command"] == "play" {
			w.cancelRetry()
		}
	case "mf-frame":
		if p := w.current; p != nil {
			pts, _ := event["pts_100ns"].(int64)
			p.observe(event["engine_id"].(uint64), event["issued_seek"].(uint64),
				event["landing_step_decision"].(string), event["transferred"] == true, pts)
			if p.complete {
				w.cancelRetry()
			} else {
				w.scheduleRetry(p)
			}
		}
	}
}

func (w *wakeMeasurement58) scheduleRetry(p *pausedSeekWake58) {
	now := time.Now()
	if w.released.IsZero() || w.retryTimer != nil || !p.canRequest(w.current, w.stream.Paused(), now.Add(wakeRetryEvery58)) {
		return
	}
	w.retryTimer = time.AfterFunc(wakeRetryEvery58, func() {
		mygo.RunOnMain(func() {
			if w.current != p {
				return
			}
			w.retryTimer = nil
			if !p.canRequest(w.current, w.stream.Paused(), time.Now()) || w.stream.Err() != nil {
				w.cancelRetry()
				return
			}
			w.mark("wake-retry-request", p)
			w.win.Invalidate()
			w.scheduleRetry(p)
		})
	})
}

func (w *wakeMeasurement58) cancelRetry() {
	if w.retryTimer != nil {
		w.retryTimer.Stop()
		w.retryTimer = nil
	}
	w.current = nil
}

func (w *wakeMeasurement58) stop() {
	if w.redrawTimer != nil {
		w.redrawTimer.Stop()
		w.redrawTimer = nil
	}
	w.cancelRetry()
	w.released = time.Time{}
}
