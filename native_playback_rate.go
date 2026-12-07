package main

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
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
	defer func() {
		if n.rateNotice != nil {
			n.rateNotice.Set(n.playbackRateNotice)
		}
	}()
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

func (n *nativePlayer) drawPlaybackRate() {
	idx := slices.Index(nativePlaybackRates[:], n.currentPlaybackRate())
	if idx < 0 {
		idx = 2 // 1×
	}
	label := nativePlaybackRateLabels[idx]
	s := n.stream
	ready := func() bool { return s != nil && s.Ready() && !s.Preparing() && s.Err() == nil }
	// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep label in a *ui.Signal and pass it
	// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	labelSignal := ui.NewSignal(label)
	ui.Select(labelSignal, nativePlaybackRateLabels[:]).Label("再生速度").Tooltip("再生速度").Style(style.Width(96)).
		Disabled(func() bool { return !ready() }).OnChange(func() {
		if !ready() {
			return
		}
		if index := slices.Index(nativePlaybackRateLabels[:], labelSignal.Peek()); index >= 0 {
			n.setPlaybackRate(nativePlaybackRates[index])
			labelSignal.Set(nativePlaybackRateLabels[slices.Index(nativePlaybackRates[:], n.currentPlaybackRate())])
		}
	})
}
