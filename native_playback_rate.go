package main

import (
	"fmt"
	"slices"

	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

var (
	nativePlaybackRates      = [...]float64{0.5, 0.75, 1, 1.25, 1.5, 1.75, 2}
	nativePlaybackRateLabels = [...]string{"0.5×", "0.75×", "1×", "1.25×", "1.5×", "1.75×", "2×"}
)

func (n *nativePlayer) currentPlaybackRate() float64 {
	if n.restorePlaybackRate != 0 {
		return n.restorePlaybackRate
	}
	if n.stream != nil {
		return n.stream.Rate()
	}
	if n.playbackRate != 0 {
		return n.playbackRate
	}
	return 1
}

func (n *nativePlayer) setPlaybackRate(rate float64) {
	if err := n.stream.TrySetRate(rate); err != nil {
		n.playbackRateNotice = fmt.Sprintf("再生速度を %g× に変更できませんでした。%g× を維持します。", rate, n.stream.Rate())
		n.playbackRate = n.stream.Rate()
		return
	}
	n.playbackRate = rate
	n.playbackRateNotice = ""
}

func (n *nativePlayer) applyRestoredPlaybackRate() {
	if rate := n.restorePlaybackRate; rate != 0 {
		n.restorePlaybackRate = 0
		if rate != n.stream.Rate() {
			n.setPlaybackRate(rate)
		}
	}
}

func (n *nativePlayer) drawPlaybackRate(c *ui.Context) {
	idx := slices.Index(nativePlaybackRates[:], n.currentPlaybackRate())
	if idx < 0 {
		idx = 2 // 1×
	}
	label := nativePlaybackRateLabels[idx]
	s := n.stream
	ready := s != nil && s.Ready() && !s.Preparing() && s.Err() == nil
	if ui.Select(c, &label, nativePlaybackRateLabels[:]).Label("再生速度").Tooltip("再生速度").Width(96).
		Disabled(!ready).Changed() && ready {
		if index := slices.Index(nativePlaybackRateLabels[:], label); index >= 0 {
			n.setPlaybackRate(nativePlaybackRates[index])
		}
	}
}
