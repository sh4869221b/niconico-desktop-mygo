package main

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/sh4869221b/niconico-desktop-mygo/internal/delivery"
	"github.com/sh4869221b/niconico-mygo-shared/mygo"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

// These tokens are stable across menu label changes and enum reordering.
var savedQuality = map[delivery.Quality]string{delivery.Auto: `"auto"`, delivery.Economy: `"economy"`, delivery.High: `"high"`}

func (p playbackPreferences) streamQuality() delivery.Quality {
	var name string
	if json.Unmarshal(p.NativeQuality, &name) == nil {
		switch name {
		case "economy":
			return delivery.Economy
		case "high":
			return delivery.High
		}
	}
	return delivery.Auto
}

func (b *browser) rememberNativeQuality(quality delivery.Quality) {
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
}

func (s *nativeQualityState) apply(n *nativePlayer) {
	n.startAt, n.retryAt, n.pauseRequested = s.at, s.at, s.paused
	n.restorePlaybackRate = s.playbackRate
	n.showComments, n.hideCommentPanel = s.showComments, s.hideCommentPanel
	n.showOverview, n.showKeys = s.showOverview, s.showKeys
	n.follow.manual = s.manualCommentFollow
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
	state.video = route.key
	if n.follow.manual && routeFor(n.descriptionSource).key == route.key {
		if first, _ := n.commentList.Visible(); first >= 0 && first < len(n.commentRows) {
			row := n.allComments[n.commentRows[first]]
			state.commentAnchor = &nativeCommentAnchor{row.VposMs, row.Body, row.author}
		} else {
			state.commentAnchor = n.pendingCommentAnchor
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

func (b *browser) drawNativeQuality(c *ui.Context, p *playerWindow, n *nativePlayer, change func(*playerWindow, *nativePlayer, delivery.Quality)) {
	names := []string{"自動", "通信量を抑える", "高画質"}
	current := names[n.quality]
	if ui.Select(c, &current, names).Label("配信画質").Tooltip("自動は利用可能な画質からHLSプレーヤーが選択します").Width(156).Disabled(n.loadingStream).Changed() &&
		!b.closed && b.player == p && p.native == n {
		if index := slices.Index(names, current); index >= 0 {
			quality := delivery.Quality(index)
			b.rememberNativeQuality(quality)
			change(p, n, quality)
		}
	}
}

func (b *browser) switchNativeQuality(p *playerWindow, n *nativePlayer, quality delivery.Quality) {
	route := routeFor(p.target)
	state := b.captureNativeQuality(n, route)
	go mygo.RunOnMain(func() {
		if !b.closed && b.player == p && p.native == n {
			b.loadNativePlayerQuality(p, route, quality, state)
		}
	})
}
