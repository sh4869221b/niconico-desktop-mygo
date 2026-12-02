//go:build mygo_compare_native_ui

package main

import (
	"time"

	"github.com/egoist/mygo/ui/video"
)

type nativeGuestTerminal struct {
	Observation     string               `json:"observation"`
	PositionMS      *int64               `json:"app_observed_position_ms,omitempty"`
	PositionTrusted bool                 `json:"app_position_confirmed"`
	DurationMS      *int64               `json:"app_observed_duration_ms,omitempty"`
	MPV             *video.MPVTerminal   `json:"mpv_before_shutdown,omitempty"`
	HLS             *hlsTerminalSnapshot `json:"relay_before_shutdown,omitempty"`
}

func (b *browser) enableNativeGuestTerminal(n *nativePlayer) bool {
	g := b.nativeGuest
	if g == nil || !g.captureTerminal {
		return false
	}
	n.beforeFailure = func() {
		g.capturePlaybackTerminal(n, "fail-stream", 0, 0, false)
	}
	return true
}

func (g *nativeGuestRun) endBeforeLimit(n *nativePlayer, position, duration time.Duration, confirmed bool) {
	// A confirmed position on the first Ended view must not be lost merely
	// because there is no subsequent regular observation before we quit.
	if confirmed {
		g.lastPositionMS, g.positionObserved = position.Milliseconds(), true
	}
	g.capturePlaybackTerminal(n, "app-ended", position, duration, confirmed)
	g.stop("ended-before-limit")
}

func (g *nativeGuestRun) capturePlaybackTerminal(n *nativePlayer, observation string, position, duration time.Duration, confirmed bool) {
	if !g.captureTerminal || g.terminal != nil || g.reason != "" {
		return
	}
	s := &nativeGuestTerminal{Observation: observation, PositionTrusted: confirmed}
	if observation != "fail-stream" {
		s.PositionMS, s.DurationMS = new(position.Milliseconds()), new(duration.Milliseconds())
	}
	if n.terminalSnapshot != nil {
		s.MPV = new(n.terminalSnapshot())
	}
	if n.relay != nil {
		s.HLS = n.relay.terminal.snapshot()
	}
	g.terminal = s
}
