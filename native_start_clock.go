package main

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// watchVisibleDeadline consumes the allowance only while this view is visible.
func watchVisibleDeadline(c *ui.Context, allowance time.Duration, stillPreparing func() bool, expire func()) {
	hidden := c.WindowHidden()
	remaining := allowance
	var started time.Time
	var cancel func()
	stop := func() {
		if cancel != nil {
			cancel()
			cancel = nil
			remaining = max(0, remaining-c.Now().Sub(started))
		}
	}
	ui.Watch(func() bool {
		return !hidden.Get() && stillPreparing()
	}, func(running, _ bool) {
		stop()
		if !running {
			return
		}
		started = c.Now()
		cancel = c.After(remaining, func() {
			if !hidden.Get() && stillPreparing() {
				expire()
			}
		})
	})
	ui.OnCleanup(stop)
}
