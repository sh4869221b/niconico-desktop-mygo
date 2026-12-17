package main

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type streamQuality uint8

const (
	qualityAuto streamQuality = iota
	qualityEconomy
	qualityHigh
)

// These tokens are stable across menu label changes and enum reordering.
var savedQuality = map[streamQuality]string{qualityAuto: `"auto"`, qualityEconomy: `"economy"`, qualityHigh: `"high"`}

func (p playbackPreferences) streamQuality() streamQuality {
	var name string
	if json.Unmarshal(p.NativeQuality, &name) == nil {
		switch name {
		case "economy":
			return qualityEconomy
		case "high":
			return qualityHigh
		}
	}
	return qualityAuto
}

func (b *browser) rememberNativeQuality(quality streamQuality) {
	b.nativeQuality = quality
	b.nativeQualityNotice = ""
	token := savedQuality[quality]
	if saver := b.nativeQualitySaves; saver != nil {
		saver.pending = token
		b.startNextNativeQualitySave()
		return
	}
	b.reportNativeQualitySave(saveNativeQuality(b.playbackPath, token))
}

func saveNativeQuality(path, token string) error {
	return updatePlayback(path, func(prefs *playbackPreferences) {
		prefs.NativeQuality = json.RawMessage(token)
	})
}

// Auto exposes all permitted combinations to the HLS player. Manual modes
// request one pair, ordered by the service's qualityLevel, not by its name.
func qualityOutputs(videos, audios []mediaTrack, quality streamQuality) [][2]string {
	available := func(tracks []mediaTrack) []mediaTrack {
		var out []mediaTrack
		seen := map[string]bool{}
		for _, track := range tracks {
			if track.IsAvailable && track.ID != "" && !seen[track.ID] {
				out = append(out, track)
				seen[track.ID] = true
			}
		}
		slices.SortStableFunc(out, func(a, b mediaTrack) int {
			if a.QualityLevel < b.QualityLevel {
				return -1
			}
			if a.QualityLevel > b.QualityLevel {
				return 1
			}
			return 0
		})
		return out
	}
	v, a := available(videos), available(audios)
	if len(v) == 0 || len(a) == 0 {
		return nil
	}
	if quality == qualityEconomy {
		return [][2]string{{v[0].ID, a[0].ID}}
	}
	if quality == qualityHigh {
		return [][2]string{{v[len(v)-1].ID, a[len(a)-1].ID}}
	}
	var outputs [][2]string
	for _, video := range v {
		for _, audio := range a {
			outputs = append(outputs, [2]string{video.ID, audio.ID})
		}
	}
	return outputs
}

type nativeCommentAnchor struct {
	position int64
	body     string
	author   commentAuthor
}

type nativeQualityState struct {
	video                          string
	commentAnchor                  *nativeCommentAnchor
	at                             time.Duration
	paused, muted                  bool
	volume, playbackRate           float64
	showComments, hideCommentPanel bool
	showOverview, showKeys         bool
	manualCommentFollow            bool
	focusQuality                   bool
}

func (s *nativeQualityState) apply(n *nativePlayer) {
	n.startAt, n.retryAt, n.pauseRequested = s.at, s.at, s.paused
	n.restorePlaybackRate = s.playbackRate
	n.showComments, n.hideCommentPanel = s.showComments, s.hideCommentPanel
	n.showOverview, n.showKeys = s.showOverview, s.showKeys
	n.follow.manual = s.manualCommentFollow
	n.focusQuality = s.focusQuality
	if routeFor(n.descriptionSource).key == s.video {
		n.pendingCommentAnchor = s.commentAnchor
	}
	n.displayPending = false
}

func (b *browser) captureNativeQuality(n *nativePlayer, route screenRoute) *nativeQualityState {
	state := &nativeQualityState{at: route.startTime(), muted: b.nativeMuted, volume: b.nativeVolume / 100.0}
	if n.qualityRestore != nil {
		state.at = n.qualityRestore.at
	}
	state.paused = n.pauseRequested
	state.playbackRate = n.currentPlaybackRate()
	state.showComments, state.hideCommentPanel = n.showComments, n.hideCommentPanel
	state.showOverview, state.showKeys = n.showOverview, n.showKeys
	state.manualCommentFollow = n.follow.manual
	state.focusQuality = n.focusQuality || n.qualityControl.Focused()
	state.video = route.key
	if n.follow.manual && routeFor(n.descriptionSource).key == route.key {
		state.commentAnchor = n.pendingCommentAnchor
		if list := n.commentList; list != nil && list.Valid() {
			if first, last := list.Visible(); first >= 0 && first < last && first < len(n.commentRows) {
				row := n.allComments[n.commentRows[first]]
				state.commentAnchor = &nativeCommentAnchor{row.VposMs, row.Body, row.author}
			}
		}
	}
	if s := n.stream; s != nil {
		state.paused, state.muted, state.volume = s.Paused(), s.Muted(), s.Volume()
		if s.Ready() && !s.Preparing() {
			state.at = s.Position()
		}
	} else if !n.loadingStream {
		state.at, state.paused = n.retryAt, n.retryPaused
	}
	return state
}

func (b *browser) drawNativeQuality(p *playerWindow, n *nativePlayer, change func(*playerWindow, *nativePlayer, streamQuality)) {
	names := []string{"自動", "通信量を抑える", "高画質"}
	current := names[n.quality]
	// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep current in a *ui.Signal and pass it
	// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	currentSignal := ui.NewSignal(current)
	control := ui.Select(currentSignal, names).Label("配信画質").Tooltip("自動は利用可能な画質からHLSプレーヤーが選択します").Style(style.Width(156)).Disabled(n.loadingStream).OnChange(func() {
		if b.closed || b.player != p || p.native != n {
			return
		}
		if index := slices.Index(names, currentSignal.Peek()); index >= 0 {
			quality := streamQuality(index)
			b.rememberNativeQuality(quality)
			change(p, n, quality)
		}
	})
	n.qualityControl = control
	if n.focusQuality && !n.loadingStream {
		control.AutoFocus()
		n.focusQuality = false
	}
}

func (b *browser) switchNativeQuality(p *playerWindow, n *nativePlayer, quality streamQuality) {
	route := routeFor(p.target)
	state := b.captureNativeQuality(n, route)
	go mygo.RunOnMain(func() {
		if !b.closed && b.player == p && p.native == n {
			b.loadNativePlayerQuality(p, route, quality, state)
		}
	})
}
