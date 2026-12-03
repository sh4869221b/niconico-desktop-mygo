//go:build amd64 && mygo_mfgpudiag && !mygo_measure58 && !mygo_measure60

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
)

const mfGPURealTarget = home + "watch/" + mfGPURealVideo

type mfGPURealGeometry struct {
	Video         ui.ComparisonPaintGeometry
	Panel, List   ui.Rect
	Overlay       ui.Rect // local to the video viewport, in DIPs
	ReducedMotion bool
}

type mfGPURealRun struct {
	options           mfGPURealOptions
	progress          mfGPURealProgress
	file              *os.File
	stats             *video.MFGPUStats
	disable           func()
	watchdog          *time.Timer
	guiReady          bool
	attempt           *nativePlayer
	owner             *video.MFGPUFixture
	started, sampleAt time.Time
	paintSample       bool
	geometry, sampled mfGPURealGeometry
	stability         int
	receipt           mfGPURealReceipt
	reset             func()
}

type mfGPURealReceipt struct {
	WarmStartUnixMS, WarmEndUnixMS                  int64
	DisplayHz                                       float32
	Mode, Phase, Path, Reason                       string
	RequestedQuality                                string
	DecodedWidth, DecodedHeight                     int
	FirstFrameMS                                    int64
	FirstPositionMS, StartPositionMS, EndPositionMS int64
	BufferedViews, Views                            int
	Danmaku, CommentList, Follow                    bool
	CueCount, ListRowCount                          int
	Geometry                                        mfGPURealGeometry
	OwnerRetired                                    bool
	Warm                                            video.MFGPUStatsSummary
}

var activeMFGPUReal *mfGPURealRun

func configureMFGPUReal(args []string, initial string) (string, error) {
	options, err := parseMFGPUReal(args)
	if err != nil || options.mode == "" {
		return initial, err
	}
	for _, name := range []string{"MYGO_UNCAPPED", "MYGO_GPU"} {
		if os.Getenv(name) != "" {
			return "", fmt.Errorf("unset %s for MF GPU comparison", name)
		}
	}
	file, err := os.OpenFile(options.receipt, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", errors.New("cannot reserve a new diagnostic receipt file")
	}
	from, to := options.interval()
	activeMFGPUReal = &mfGPURealRun{options: options, file: file, progress: mfGPURealProgress{from: from, to: to},
		receipt: mfGPURealReceipt{Mode: options.mode, Phase: options.phase}}
	return mfGPURealTarget, nil
}

func (b *browser) mfGPURealWaitForGUI() {
	if r := activeMFGPUReal; r != nil {
		b.win.OnReadyToShow(func() {
			r.guiReady = true
			b.win.Invalidate()
		})
		r.reset = r.setDeadline(55*time.Second, "startup-timeout")
	}
}

func (r *mfGPURealRun) setDeadline(delay time.Duration, reason string) func() {
	if r.watchdog != nil {
		r.watchdog.Stop()
	}
	valid := true
	r.watchdog = time.AfterFunc(delay, func() {
		mygo.RunOnMain(func() {
			if valid {
				r.stop(reason)
			}
		})
	})
	return func() { valid = false; r.watchdog.Stop() }
}

func (b *browser) mfGPURealPlayDetail(route screenRoute) {
	r := activeMFGPUReal
	if r == nil || !r.guiReady || r.progress.requested || r.receipt.Reason != "" || b.closed ||
		b.busy || b.loginBusy || route.kind != screenVideo || route.target != mfGPURealTarget {
		return
	}
	switch {
	case b.resultErr != nil:
		r.stop("detail-unavailable")
	case b.loginState != loginAuthenticated:
		r.stop("login-not-confirmed")
	case b.playMode != nativePlayback || b.playbackBlocked || b.nativeQuality != qualityHigh:
		r.stop("saved-native-high-required")
	case b.player != nil:
		r.stop("another-player-open")
	case r.progress.request():
		b.openPlayer(route.target) // The regular detail Play command.
	}
}

func (b *browser) mfGPURealAttempt(p *playerWindow, n *nativePlayer, route screenRoute, restore *nativeQualityState) bool {
	r := activeMFGPUReal
	if r == nil {
		return true
	}
	if r.receipt.Reason != "" {
		return false
	}
	if !r.progress.attempt(route.target == mfGPURealTarget && n.quality == qualityHigh &&
		n.startAt == 0 && restore == nil && b.loginState == loginAuthenticated) {
		r.stop("unexpected-playback-attempt")
		return false
	}
	r.attempt = n
	r.receipt.RequestedQuality = "high"
	opened := time.Now()
	p.win.OnClosed(func() { r.stop("player-closed") })
	r.reset()
	r.reset = r.setDeadline(50*time.Second, "first-frame-timeout")
	r.started = opened
	return true
}

func openNativePlayerRelay(n *nativePlayer, relay *hlsRelay, local string, authenticatedRequest bool) (*ui.VideoPlayer, error) {
	r := activeMFGPUReal
	if r == nil {
		return video.OpenURL(local)
	}
	if r.receipt.Reason != "" || !r.progress.open(n == r.attempt && relay != nil && authenticatedRequest) {
		r.stop("signed-in-relay-not-confirmed")
		return nil, errors.New("comparison requires the normal signed-in relay")
	}
	r.stats, r.disable = video.EnableMFGPURealStats()
	if r.options.mode == "baseline" {
		r.receipt.Path = "mf-ui-shared-texture"
		return video.OpenURL(local)
	}
	r.receipt.Path = "mf-owner-gpu-private"
	owner, err := video.OpenMFGPURelay(local)
	if err != nil {
		return nil, err
	}
	r.owner = owner
	return owner.Player, nil
}

func observeMFGPURealView(n *nativePlayer, c *ui.Context, root ui.Element, position time.Duration, confirmed bool) {
	r := activeMFGPUReal
	if r == nil || n != r.attempt || r.receipt.Reason != "" {
		return
	}
	r.paintSample = false
	now := time.Now()
	if r.progress.measuring && (c.WindowHidden() || !c.WindowActive()) {
		r.stop("player-not-visible-and-active")
		return
	}
	s := n.stream
	if s == nil {
		if !n.loadingStream {
			r.stop("ordinary-player-failed")
		}
		return
	}
	if r.stats != nil {
		if !r.stats.BindWindow(c.MFGPURenderWindow()) {
			return // the real renderer handle is not established yet
		}
	}
	video.MFGPUView()
	if s.Ended() {
		r.stop("ended-before-limit")
		return
	}
	if !s.Ready() || s.Preparing() {
		return
	}
	width, height := s.Size()
	r.receipt.DecodedWidth, r.receipt.DecodedHeight = width, height
	if !mfGPURealRaster(width, height) {
		r.stop("decoded-raster-not-1080p")
		return
	}
	if r.receipt.FirstFrameMS == 0 {
		r.receipt.FirstFrameMS = max(1, now.Sub(r.started).Milliseconds())
		if r.receipt.FirstFrameMS > 50000 {
			r.stop("first-frame-timeout")
			return
		}
		r.reset()
		limit := 70 * time.Second
		if r.options.phase == "warm" {
			limit = 14 * time.Minute
		}
		r.reset = r.setDeadline(limit, "playback-wall-timeout")
	}
	if s.Muted() {
		r.stop("normal-unmuted-playback-required")
		return
	}
	if !s.Playing() {
		r.stop("playback-paused")
		return
	}
	stateOK := n.showComments && !n.hideCommentPanel && !n.follow.manual && !n.manageNG &&
		!n.commentsLoading && !n.commentsFailed && len(n.comments) > 0 && len(n.commentRows) > 0
	if r.progress.measuring && (!stateOK || len(n.comments) != r.receipt.CueCount || len(n.commentRows) != r.receipt.ListRowCount) {
		r.stop("comment-state-changed")
		return
	}
	if r.progress.measuring {
		r.receipt.Views++
		if s.Buffering() {
			r.receipt.BufferedViews++
		}
	}
	if !confirmed {
		if r.progress.measuring {
			r.stop("clock-unconfirmed")
		}
		return
	}
	if !r.progress.sawClock {
		r.receipt.FirstPositionMS = position.Milliseconds()
	}
	// Sample actual paint operations twice and then twice per second. Always
	// recheck at window boundaries so the receipt can't use a stale sample.
	startBoundary := !r.progress.measuring && position >= r.progress.from
	endBoundary := r.progress.measuring && position >= r.progress.to
	if startBoundary || endBoundary {
		hz := c.MFGPUDisplayHz()
		if hz <= 0 || endBoundary && hz != r.receipt.DisplayHz {
			r.stop("display-rate-changed-or-unverified")
			return
		}
		r.receipt.DisplayHz = hz
	}
	if r.stability < 2 || now.Sub(r.sampleAt) >= 500*time.Millisecond || startBoundary || endBoundary {
		r.paintSample = true
		r.sampleAt = now
		r.sampled = mfGPURealGeometry{ReducedMotion: c.Preferences().ReduceMotion}
		root.DrawOver(func(_ *ui.Painter, _ ui.Rect) {
			r.commitGeometry(n, position, stateOK, startBoundary, endBoundary)
		})
	}
	if !startBoundary && !endBoundary {
		if _, _, reason := r.progress.clock(position, false); reason != "" {
			r.stop(reason)
		}
	}
}

func mfGPURealHasBox(r ui.Rect) bool { return r.W > 0 && r.H > 0 }

func (r *mfGPURealRun) commitGeometry(n *nativePlayer, position time.Duration, stateOK, startBoundary, endBoundary bool) {
	if r.receipt.Reason != "" {
		return
	}
	s := r.sampled
	valid := s.Video.Framebuffer[0] > 0 && s.Video.Framebuffer[1] > 0 &&
		s.Video.Scale > 0 && s.Video.WindowScale > 0 && mfGPURealHasBox(s.Video.Box) &&
		mfGPURealHasBox(s.Video.Picture) && mfGPURealHasBox(s.Panel) && mfGPURealHasBox(s.List) && mfGPURealHasBox(s.Overlay)
	switch {
	case !valid:
		r.stability = 0
	case s != r.geometry:
		r.geometry, r.stability = s, 1
	default:
		r.stability = min(2, r.stability+1)
	}
	if r.progress.measuring && (!valid || s != r.receipt.Geometry) {
		r.stop("geometry-changed-or-unverified")
		return
	}
	if !startBoundary && !endBoundary {
		return
	}
	start, end, reason := r.progress.clock(position, stateOK && r.stability == 2)
	if reason != "" {
		r.stop(reason)
		return
	}
	if start {
		r.receipt.Geometry = s
		r.receipt.Danmaku, r.receipt.CommentList, r.receipt.Follow = true, true, true
		r.receipt.CueCount, r.receipt.ListRowCount = len(n.comments), len(n.commentRows)
		r.receipt.StartPositionMS = position.Milliseconds()
		r.stats.Start(time.Now())
	}
	if end {
		r.receipt.EndPositionMS = position.Milliseconds()
		r.stop("complete")
	}
}

func observeMFGPURealPaint(n *nativePlayer, element ui.Element, part string) {
	r := activeMFGPUReal
	if r == nil || n != r.attempt || r.receipt.Reason != "" || !r.paintSample {
		return
	}
	var player *ui.VideoPlayer
	if part == "video" {
		player = n.stream
	}
	element.ObserveComparisonPaint(player, func(g ui.ComparisonPaintGeometry) {
		switch part {
		case "video":
			r.sampled.Video = g
			w, h := player.Size()
			v := n.commentViewport
			r.sampled.Overlay = danmakuBounds(v, videoBounds(v, w, h))
		case "panel":
			r.sampled.Panel = g.Box
		case "list":
			r.sampled.List = g.Box
		}
	})
}

func mfGPURealInterruption(n *nativePlayer, reason string) {
	if r := activeMFGPUReal; r != nil && n == r.attempt {
		r.stop(reason)
	}
}

func (r *mfGPURealRun) stop(reason string) {
	if r.receipt.Reason != "" {
		return
	}
	r.receipt.Reason = reason
	if r.reset != nil {
		r.reset()
	}
	if r.stats != nil {
		r.stats.Finish(time.Now())
	}
	mygo.App.Quit()
}

func finishMFGPUReal(appErr error) error {
	r := activeMFGPUReal
	if r == nil {
		return appErr
	}
	activeMFGPUReal = nil
	if r.receipt.Reason == "" {
		r.receipt.Reason = "app-exited-before-limit"
	}
	if appErr != nil && r.receipt.Reason == "complete" {
		r.receipt.Reason = "app-quit-failed"
	}
	if r.owner != nil {
		select {
		case <-r.owner.Done():
			r.receipt.OwnerRetired = r.owner.CloseResult() == nil
		case <-time.After(5 * time.Second):
		}
	} else {
		r.receipt.OwnerRetired = r.options.mode == "baseline"
	}
	if r.stats != nil {
		r.disable()
		r.receipt.Warm = r.stats.Summary()
		if !r.receipt.Warm.Start.IsZero() && !r.receipt.Warm.End.IsZero() {
			r.receipt.WarmStartUnixMS = r.receipt.Warm.Start.UnixMilli()
			r.receipt.WarmEndUnixMS = r.receipt.Warm.End.UnixMilli()
		}
	}
	if err := json.NewEncoder(r.file).Encode(r.receipt); err != nil {
		r.file.Close()
		return errors.New("cannot write the diagnostic receipt")
	}
	if err := r.file.Close(); err != nil {
		return errors.New("cannot close the diagnostic receipt")
	}
	if r.receipt.Reason != "complete" || !r.receipt.OwnerRetired {
		return errors.New("comparison did not complete, see the diagnostic receipt")
	}
	return nil
}
