//go:build mygo_compare_native_ui

package main

import (
	"time"

	"github.com/egoist/mygo/ui/video"
)

type nativeGuestTerminal struct {
	Observation      string               `json:"observation"`
	PositionMS       *int64               `json:"app_observed_position_ms,omitempty"`
	PositionTrusted  bool                 `json:"app_position_confirmed"`
	DurationMS       *int64               `json:"app_observed_duration_ms,omitempty"`
	MPV              *video.MPVTerminal   `json:"mpv_before_shutdown,omitempty"`
	HLS              *hlsTerminalSnapshot `json:"relay_before_shutdown,omitempty"`
	DecisionNS       *int64               `json:"app_observation_ns,omitempty"`
	HLSAfterShutdown *hlsTerminalSnapshot `json:"relay_after_shutdown,omitempty"`
	MPVAfterShutdown *video.MPVTerminal   `json:"mpv_after_app_run,omitempty"`
	relay            *hlsTerminalEvidence
	mpvSnapshot      func() video.MPVTerminal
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
	if n.relay != nil && n.relay.terminal != nil {
		s.relay = n.relay.terminal
		s.DecisionNS = new(s.relay.stamp())
	}
	if observation != "fail-stream" {
		s.PositionMS, s.DurationMS = new(position.Milliseconds()), new(duration.Milliseconds())
	}
	if n.terminalSnapshot != nil {
		s.mpvSnapshot = n.terminalSnapshot
		s.MPV = new(n.terminalSnapshot())
	}
	if s.relay != nil {
		s.HLS = s.relay.snapshot()
	}
	g.terminal = s
}

func (s *nativeGuestTerminal) captureAfterAppRun() {
	if s == nil {
		return
	}
	if s.mpvSnapshot != nil {
		s.MPVAfterShutdown = new(s.mpvSnapshot())
	}
	if s.relay != nil {
		s.HLSAfterShutdown = s.relay.finalSnapshot()
	}
}
