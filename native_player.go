package main

import (
	"context"
	"strconv"
	"time"

	"github.com/sh4869221b/niconico-desktop-mygo/internal/delivery"
	"github.com/sh4869221b/niconico-mygo-shared/danmaku"
	"github.com/sh4869221b/niconico-mygo-shared/density"
	"github.com/sh4869221b/niconico-mygo-shared/mygo"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
	"github.com/sh4869221b/niconico-mygo-shared/playback"
)

type nativePlayer struct {
	fullScreen                    *fullScreenPanels
	commentPanel, commentButton   ui.Handle
	overviewPanel, overviewButton ui.Handle
	followButton, ngButton        ui.Handle

	cancel                context.CancelFunc
	stream                *ui.VideoPlayer
	relay                 *hlsRelay
	startDeadline         time.Duration
	loadingStream         bool
	pauseRequested        bool
	stagedComments        *nativeCommentData
	comments              []danmaku.Cue
	danmaku               danmakuOverlay
	danmakuFPS            int
	commentViewport       ui.Rect
	status, commentNotice string
	startAt               time.Duration
	scrub                 ui.SliderScrub
	showComments          bool
	recorded              bool
	hideCommentPanel      bool
	showOverview          bool
	description           []descriptionPart
	descriptionSource     string
	publisher             videoPublisher
	allComments           []timedComment
	allCues               []danmaku.Cue
	filteredCues          []danmaku.Cue
	commentRows           []int
	heatmap               density.Histogram
	commentList           ui.ListState
	commentTimes          [16]commentTime
	manageNG              bool
	ngNotice              string
	pendingNG             commentNGEdit
	follow                commentFollow
	pendingCommentAnchor  *nativeCommentAnchor
	tags                  []string
	tagNotice             string
	selectedComment       int
	focusCommentList      bool
	quality               delivery.Quality
	qualityRestore        *nativeQualityState
	playbackRate          float64 // Last accepted speed, also kept after a playback error.
	restorePlaybackRate   float64 // Applied once the replacement stream is ready.
	playbackRateNotice    string
	videoID               string
	handoffKnown          bool
	retryAt               time.Duration
	sharePositionInvalid  bool
	retryPaused           bool
	showKeys              bool
	displayPending        bool

	startTarget                            time.Duration
	startGate                              danmakuStartGate
	startViewport                          ui.Rect
	startWindowWidth, startWindowHeight    float32
	startMetrics                           *danmakuStartWork
	startMetricsAllowed, startMetricsTried bool

	metadataCtx                      context.Context
	metadataRoute                    screenRoute
	metadataWatch                    watchData
	tagLoading, tagFailed            bool
	commentsLoading, commentsFailed  bool
	tagGeneration, commentGeneration uint64
}

const defaultNativeVolume = 80

func (b *browser) drawPlayer(p *playerWindow, c *ui.Context) {
	var screen playerScreen
	if p.win != nil {
		screen = p.win
	}
	b.drawPlayerContent(p, c, screen)
}

func (b *browser) drawPlayerContent(p *playerWindow, c *ui.Context, screen playerScreen) {
	c.SetTheme(p.themeCache.theme(c.Theme()))
	n := p.native
	if n == nil {
		p.draw(c, func(mode playbackMode) { b.recoverPlayer(p, mode) })
		return
	}
	full := screen != nil && screen.IsFullScreen()
	b.prepareNativeView(c, p, n, full)
	w, h := c.Size()
	ui.Column(c).Fill().Background(c.Theme().Surface).Children(func() {
		b.drawNativeToolbar(c, p, n, screen, full, h)
		n.checkDecoder(c)
		if n.stream == nil {
			ui.Column(c).Grow(1).FillWidth().Padding(20).Justify(ui.Center).Children(func() {
				ui.Text(c, n.status).Role(ui.RoleStatus).Wrap()
				if !n.loadingStream && ui.Button(c, "独自プレーヤーで再試行").Clicked() {
					go mygo.RunOnMain(func() {
						if b.ownsNative(p, n) {
							route := routeFor(p.target)
							b.loadNativePlayerQuality(p, route, n.quality, b.captureNativeQuality(n, route))
						}
					})
				}
			})
			return
		}

		frame := b.sampleNativeFrame(p, n)
		b.drawNativePicture(c, p, n, frame.current, w, h)
		b.drawNativeTransport(c, n, frame, h)
	})
	b.finishNativeFrame(c, p, n, screen, full)
}

// Apply the current preferences and pending edits exactly once before
// toolbar actions. A quality switch can restore a different playback rate.
func (b *browser) prepareNativeView(c *ui.Context, p *playerWindow, n *nativePlayer, full bool) {
	changed := full != (n.fullScreen != nil)
	if changed {
		if full {
			n.enterFullScreen(c)
		} else {
			n.leaveFullScreen(c)
		}
	}
	if n.displayPending || changed {
		if n.displayPending {
			b.applyNativeDisplay(n, c.Preferences().ReduceMotion)
			n.displayPending = false
		}
		b.fetchVisibleNativeComments(p, n)
	}
	b.applyPendingCommentNG(n)
	if s := n.stream; n.restorePlaybackRate != 0 && s != nil && s.Ready() && !s.Preparing() && s.Err() == nil {
		n.applyRestoredPlaybackRate()
	}
}

func (b *browser) drawNativeToolbar(c *ui.Context, p *playerWindow, n *nativePlayer, screen playerScreen, full bool, h float32) {
	if p.progressSaveNotice != "" {
		ui.Text(c, p.progressSaveNotice).Wrap().Role(ui.RoleStatus)
	}
	ui.Scroll(c.Key("player-toolbar")).FillWidth().MaxHeight(h * 0.15).Shrink(0).Children(func() {
		ui.Row(c).FillWidth().Padding(8, 12).Gap(8).Wrap().AlignItems(ui.Center).Children(func() {
			ui.Text(c, "独自プレーヤー（試験版）").Bold()
			b.drawNativeQuality(c, p, n, b.switchNativeQuality)
			n.drawPlaybackRate(c)
			fullscreen := fullscreenButton(c, full).Disabled(screen == nil)
			if playerToggleButton(c, fullscreen) {
				screen.SetFullScreen(!full)
				c.Invalidate()
			}
			if ui.Button(c, "操作キー").Checked(n.showKeys).Clicked() {
				n.showKeys = !n.showKeys
			}
			if ui.Button(c, "公式 WebView で開く").Clicked() {
				b.openPlayerMode(p.target, webPlayback)
			}
			if n.stream != nil && ui.Button(c, "弾幕を表示").Checked(n.showComments).Clicked() {
				b.toggleNativeDanmaku(p, n)
			}
			if n.stream != nil && ui.Button(c, "コメント一覧").Bind(&n.commentButton).Checked(n.commentsVisible()).Clicked() {
				b.toggleCommentPanel(p, n)
			}
			p.drawNativeSharing(c, n)
			if n.loadingStream {
				if playerToggleButton(c, playbackButton(c, !n.pauseRequested)) {
					n.pauseRequested = !n.pauseRequested
				}
			}
		})
		if n.showKeys {
			ui.Text(c, "Space: 再生・一時停止 / M: ミュート / F11: 全画面切替 / Esc: 全画面解除。フォーカス中のボタン・コメント一覧・メニュー・スライダーの操作を優先します。").Wrap()
		}
		if b.nativeDisplayNotice != "" {
			ui.Text(c, b.nativeDisplayNotice).Role(ui.RoleStatus).Wrap()
		}
		if b.nativeQualityNotice != "" {
			ui.Text(c, b.nativeQualityNotice).Role(ui.RoleStatus).Wrap()
		}
	})
	if n.playbackRateNotice != "" {
		ui.Text(c, n.playbackRateNotice).Role(ui.RoleStatus).Wrap()
	}
}

func (b *browser) drawNativePicture(c *ui.Context, p *playerWindow, n *nativePlayer, current time.Duration, w, h float32) {
	t := c.Theme()
	compact := w < 780
	var body ui.Element
	if compact {
		body = ui.Column(c)
	} else {
		body = ui.Row(c)
	}
	body.FillWidth().Grow(1).MinHeight(0).Gap(8).Padding(0, 8).AlignItems(ui.Stretch).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).MinHeight(0).Children(func() {
			b.drawNativeVideoInfo(c, n, h, p.previousViewAt)
			n.danmakuFPS = b.nativeDisplay.DanmakuFPS
			drawNativeVideo(c, n, current, b.commentNG.blocked)
		})
		if !n.commentsVisible() {
			return
		}
		panel := ui.Column(c).Bind(&n.commentPanel).Padding(6, 8).Gap(5).Border(1, t.Border).Radius(6).Background(t.Background)
		if compact {
			commentsHeight := h * 0.21
			if h < 520 {
				commentsHeight = h * 0.16
			}
			panel.Height(min(144, commentsHeight)).Shrink(0).FillWidth()
		} else {
			panel.Width(max(246, min(340, w*0.30))).FillHeight()
		}
		panel.Children(func() { b.drawNativeComments(c, n, current) })
	})
}

func (b *browser) drawNativeTransport(c *ui.Context, n *nativePlayer, frame nativeFrame, h float32) {
	s, current, duration := frame.stream, frame.current, frame.duration
	ui.Scroll(c.Key("player-controls")).FillWidth().MaxHeight(h * 0.15).Shrink(0).Children(func() {
		ui.Row(c).FillWidth().Padding(8, 12).Gap(8).Wrap().AlignItems(ui.Center).Children(func() {
			if playerToggleButton(c, playbackButton(c, s.Playing())) {
				n.togglePlayback()
			}
			if target, changed := n.drawNativeSeekSlider(c, current, duration, s.Preparing(), !b.nativeDisplay.HideHeatmap); changed {
				n.seek(target, "slider-adjustment")
			}
			displayAt := current
			if preview, ok := n.scrub.Preview(); ok {
				displayAt = time.Duration(preview * float64(time.Second))
			}
			ui.Text(c, playback.FormatTime(displayAt)+" / "+playback.FormatDuration(duration))
			volume := s.Volume() * 100
			if ui.Slider(c, &volume, 0, 100).Step(1).Width(94).Label("音量").Tooltip("音量").Changed() {
				b.nativeVolume = volume
				s.SetVolume(volume / 100)
				b.saveNativeAudio()
			}
			ui.Text(c, strconv.Itoa(int(volume+0.5))+"%").Width(c.Theme().Rem(3)).TextAlign(ui.End)
			if playerToggleButton(c, muteButton(c, s.Muted())) {
				b.toggleNativeMute(s)
			}
		})
	})
	if b.nativeAudioNotice != "" {
		ui.Text(c, b.nativeAudioNotice).Role(ui.RoleStatus).Wrap()
	}
}

func (b *browser) finishNativeFrame(c *ui.Context, p *playerWindow, n *nativePlayer, screen playerScreen, full bool) {
	// Drawing the video first synchronizes the engine's latest state. The
	// final frame can then record completion even if no next frame is scheduled.
	b.recordPlaybackProgress(p, c.Now(), false)
	if !c.FocusTakesText() && !n.commentList.FocusWithin(c) {
		if playerToggleShortcut(c, ui.KeySpace) {
			if n.stream != nil {
				n.togglePlayback()
			} else if n.loadingStream {
				n.pauseRequested = !n.pauseRequested
			}
		}
		if n.stream != nil && playerToggleShortcut(c, ui.KeyM) {
			b.toggleNativeMute(n.stream)
		}
	}
	if screen != nil {
		if playerToggleShortcut(c, ui.KeyF11) {
			screen.SetFullScreen(!full)
			c.Invalidate()
		}
		if full && playerToggleShortcut(c, ui.KeyEscape) {
			screen.SetFullScreen(false)
			c.Invalidate()
		}
	}
	// Process keyboard, comment and playback actions before a pointer release
	// can commit, so an action in the same frame can supersede the preview.
	if !c.WindowActive() || p.native != n || n.stream == nil || n.stream.Preparing() {
		n.scrub.Cancel()
	} else if seconds, released := n.scrub.Commit(); released {
		if duration := n.stream.Duration(); duration > 0 {
			n.seek(min(time.Duration(seconds*float64(time.Second)), duration), "slider-release")
		}
	}
}

func (n *nativePlayer) drawNativeSeekSlider(c *ui.Context, current, duration time.Duration, preparing, showHeatmap bool) (time.Duration, bool) {
	scrub := &n.scrub
	if preparing || duration <= 0 || !c.WindowActive() {
		scrub.Cancel()
	}
	if duration <= 0 {
		return 0, false
	}
	seconds := current.Seconds()
	slider := ui.ScrubSlider(c, &seconds, 0, duration.Seconds(), scrub).Grow(1).MinWidth(50).Label("再生位置").Value(playback.FormatTime(current)).Disabled(preparing).KeyboardStep(5, 30)
	hint := "矢印: 5秒移動 / Page Up・Down: 30秒移動 / Home・End: 先頭・末尾"
	if showHeatmap {
		if info := n.drawHeatmap(c, slider, duration); info != "" {
			hint = info + "\n" + hint
		}
	}
	slider.Tooltip(hint)
	traceSeekSlider58(c, slider)
	changed := slider.Changed()
	return time.Duration(seconds * float64(time.Second)), changed
}

func playerToggleShortcut(c *ui.Context, key ui.Key) bool {
	return c.Shortcut(0, key) && !c.ShortcutRepeated()
}

func playerToggleButton(c *ui.Context, button ui.Element) bool {
	// Handle activation keys before the button turns them into clicks.
	space := button.Shortcut(0, ui.KeySpace) && !c.ShortcutRepeated()
	enter := button.Shortcut(0, ui.KeyEnter) && !c.ShortcutRepeated()
	return button.Clicked() || space || enter
}

func (b *browser) toggleNativeMute(s *ui.VideoPlayer) {
	s.SetMuted(!s.Muted())
	b.nativeMuted = s.Muted()
	b.saveNativeAudio()
}

func nativeWaitStatus(ready, preparing, buffering bool) string {
	if !ready {
		return "デコーダーを起動し、最初の映像を待っています…"
	}
	if preparing {
		return "最初の映像の表示を待っています…"
	}
	if buffering {
		return "再バッファ中です…"
	}
	return ""
}

func (n *nativePlayer) seek(at time.Duration, source string) {
	n.startMetricsAllowed = false
	n.cancelStartMetrics()
	n.danmaku.RebuildActive()
	n.scrub.Cancel()
	if n.stream != nil {
		traceSeek58(at, source)
		n.stream.Seek(at)
		n.follow.positioned = false
	}
}

func (n *nativePlayer) togglePlayback() {
	n.cancelStartMetrics()
	n.danmaku.Prewarm.Reset()
	n.scrub.Cancel()
	if n.stream != nil {
		toggleNativePlayback(n.stream)
	}
}

func toggleNativePlayback(s *ui.VideoPlayer) {
	if s.Playing() {
		s.Pause()
	} else {
		s.Play()
	}
}

func drawNativeVideo(c *ui.Context, n *nativePlayer, current time.Duration, blocked map[commentAuthor]bool) {
	s := n.stream
	ui.Box(c).Grow(1).MinWidth(0).MinHeight(0).Children(func() {
		vw, vh := s.Size()
		windowW, windowH := c.Size()
		if w := n.startMetrics; s.Preparing() && w != nil && (w.view.scale != c.RenderScale() ||
			windowW != n.startWindowWidth || windowH != n.startWindowHeight) {
			n.cancelStartMetrics()
		}
		view := ui.Video(c, s).Fill().Fit(ui.Contain).Background(ui.RGB(0, 0, 0))
		if s.Ready() && vw > 0 && vh > 0 {
			view.HitTest(func(x, y float32, r ui.Rect) bool {
				picture := playback.VideoBounds(r, vw, vh)
				return x >= picture.X && x < picture.X+picture.W && y >= picture.Y && y < picture.Y+picture.H
			}).Cursor(ui.CursorPointer)
			if view.Clicked() {
				n.togglePlayback()
			}
		}
		if !n.showComments || !s.Ready() || s.Preparing() || len(n.comments) == 0 {
			n.danmaku.StopVideo()
			if n.showComments && s.Preparing() && n.stagedComments != nil {
				view.DrawOver(func(painter *ui.Painter, r ui.Rect) {
					if n.stream == s && s.Preparing() {
						n.startViewport = r
						n.startWindowWidth, n.startWindowHeight = windowW, windowH
						n.prepareStartMetrics(startView(r, vw, vh, painter.Scale(), danmakuFontSize(n.danmaku.FontSize)), blocked)
					}
				})
			}
			n.danmaku.Prewarm.Reset()
			return
		}
		if !s.Playing() || s.Buffering() {
			n.danmaku.Prewarm.Reset()
		}
		r := n.commentViewport
		var start *danmakuStartBatch
		if n.startMetrics != nil {
			if ui.CanMeasureSystemTextApart() {
				start = n.useStartMetrics(startView(r, vw, vh, c.RenderScale(), danmakuFontSize(n.danmaku.FontSize)), current)
			} else {
				n.cancelStartMetrics()
			}
		}
		n.danmaku.DrawVideo(c, danmaku.Bounds(r, playback.VideoBounds(r, vw, vh)), n.comments, s, n.danmakuFPS, start)
		if start != nil && len(start.Entries) == 0 {
			n.cancelStartMetrics()
		}
		view.DrawOver(func(_ *ui.Painter, r ui.Rect) {
			r.X, r.Y = 0, 0
			if n.commentViewport != r {
				n.commentViewport = r
				c.Invalidate()
			}
		})
	})
}

func (b *browser) drawNativeVideoInfo(c *ui.Context, n *nativePlayer, height float32, previousView time.Time) {
	// Cap each band against the window height even when controls wrap at large
	// text sizes. The video gets the remaining space.
	infoHeight, overviewHeight := height*0.17, height*0.18
	if height < 520 {
		// At the smallest size the metadata and overview remain scrollable.
		// Leave room for the video even when both are open and text wraps.
		infoHeight, overviewHeight = height*0.13, height*0.13
	}
	ui.Scroll(c.Key("video-info")).FillWidth().MaxHeight(min(110, infoHeight)).Shrink(0).Children(func() {
		ui.Column(c).FillWidth().Gap(4).Padding(3, 0).Children(func() {
			ui.Row(c).FillWidth().Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
				label := "概要欄を表示"
				if n.overviewVisible() {
					label = "概要欄を非表示"
				}
				if ui.Button(c.Key("overview-toggle"), label).Bind(&n.overviewButton).Checked(n.overviewVisible()).Clicked() {
					b.toggleOverview(n)
				}
				if p := n.publisher; p != (videoPublisher{}) {
					if p.name != "" {
						ui.Text(c, p.name).SingleLine().Ellipsis("…").MaxWidth(220).MinWidth(0).Focusable().Tooltip(p.name)
					}
					if p.videos != "" && ui.Button(c, "投稿動画").Label(p.linkLabel()).Clicked() {
						b.browseInMain(p.videos)
					}
					if target := p.seriesURL(); target != "" && ui.Button(c, "シリーズ").Clicked() {
						b.browseInMain(target)
					}
				}
				if !n.overviewVisible() {
					drawPreviousView(c, previousView)
				}
				s := n.stream
				if status := nativeWaitStatus(s.Ready(), s.Preparing(), s.Buffering()); status != "" {
					ui.Text(c, status).Role(ui.RoleStatus).Wrap()
				}
			})
			if n.tagNotice != "" {
				b.drawVideoTags(c, n.tags, n.tagNotice)
			}
			if n.tagFailed && ui.Button(c, "タグを再取得").Disabled(n.tagLoading).Clicked() {
				b.fetchNativeTags(b.player, n)
			}
		})
	})
	if n.overviewVisible() {
		ui.Scroll(c.Key("overview")).Bind(&n.overviewPanel).FillWidth().MaxHeight(min(160, overviewHeight)).Shrink(0).Focusable().Label("概要欄").Children(func() {
			ui.Column(c).FillWidth().Padding(6, 8).Background(c.Theme().Background).Children(func() {
				drawPreviousView(c, previousView)
				if len(n.description) == 0 {
					ui.Text(c, "概要はありません。").Wrap()
				} else {
					b.drawDescription(c, n.description, n.descriptionSource)
				}
			})
		})
	}
}
