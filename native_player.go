package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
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
	comments              []danmakuCue
	danmaku               danmakuOverlay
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
	allCues               []danmakuCue
	filteredCues          []danmakuCue
	commentRows           []int
	heatmap               commentHeatmap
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
	quality               streamQuality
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
const nativeStartTimeout = 20 * time.Second

type nativeCommentData struct {
	rows   []timedComment
	cues   []danmakuCue
	notice string
}

func (p *playerWindow) stopNative() {
	if n := p.native; n != nil {
		n.cancelStartMetrics()
		n.danmaku.prewarm.reset()
		n.scrub.Cancel()
		n.cancel()
		if n.stream != nil {
			n.stream.Close()
		}

		p.native = nil
	}
}

func (p *playerWindow) cancelNativeScrub() {
	if p.native != nil {
		p.native.scrub.Cancel()
	}
}

func (b *browser) loadNativePlayer(p *playerWindow, route screenRoute) {
	b.loadNativePlayerQuality(p, route, b.nativeQuality, nil)
}

func (b *browser) loadNativePlayerQuality(p *playerWindow, route screenRoute, quality streamQuality, restore *nativeQualityState) {
	p.stopNative()
	ctx, cancel := context.WithCancel(context.Background())
	n := newNativeAttempt(route, route.startTime(), false, cancel)
	n.danmaku.fontSize = b.danmakuFontSize
	n.quality, n.qualityRestore = quality, restore
	if restore != nil {
		restore.apply(n)
	}
	p.native, p.target = n, route.target
	p.win.SetTitle(appName + " ・ 独自プレーヤー")
	p.win.Invalidate()
	var session *http.Cookie
	ticket := uint64(0)
	if b.session != nil {
		ticket = b.loginEvidence.issue()
		session, _ = readPlaybackCookie(b.session.Cookies.List, time.Now())
	}
	active := func() bool { return !b.closed && b.player == p && p.native == n }
	go func() {
		req, cancelReq := context.WithTimeout(ctx, 25*time.Second)
		source, err := nativeStreamQuality(req, route.key, session, quality)
		cancelReq()
		local := ""
		var relay *hlsRelay
		if err == nil {
			local, relay, err = startHLS(ctx, source)
			if err != nil {
				err = errors.New("配信のローカル中継を開始できませんでした。")
			}
		}
		mygo.RunOnMain(func() {
			if !active() {
				return
			}
			n.loadingStream, n.relay = false, relay
			n.videoID = source.watch.Video.ID
			if err != nil {
				message := err.Error()
				if errors.Is(err, errSignIn) {
					if b.requireLogin(ticket) {
						message += " メイン画面でログインしてから再試行してください。"
					} else {
						message = "再生開始時のログイン状態を確認できませんでした。再試行してください。"
					}
				}
				n.failStream(message)
			} else if n.stream, err = video.OpenURL(local); err != nil {
				n.failStream("Windows の動画再生機能で配信を開けませんでした。")
			} else {
				b.applyNativeAudio(n.stream)
				if restore != nil {
					n.stream.SetVolume(restore.volume)
					n.stream.SetMuted(restore.muted)
				}
				n.startTarget = n.startAt
				n.startMetricsAllowed = n.stream.PrepareStartWithHold(n.startAt, n.holdStartPicture)
				if n.startMetricsAllowed {
					n.startAt = 0
				}
				if n.pauseRequested {
					n.stream.Pause()
				}
				n.status = ""
				p.title = source.title
				p.win.SetTitle(source.title + " ・ " + appName)
			}
			p.win.Invalidate()
		})
		if err != nil || ctx.Err() != nil {
			return
		}
		_, _, description := plainDescription(source.watch.Video.Description)
		mygo.RunOnMain(func() {
			if active() && ctx.Err() == nil {
				n.metadataCtx, n.metadataRoute, n.metadataWatch = ctx, route, source.watch
				n.description = description
				p.win.Invalidate()
				b.fetchNativeTags(p, n)
				b.fetchVisibleNativeComments(p, n)
			}
		})
	}()
}

func newNativeAttempt(route screenRoute, at time.Duration, paused bool, cancel context.CancelFunc) *nativePlayer {
	return &nativePlayer{
		descriptionSource: route.target, cancel: cancel, loadingStream: true, status: "配信を準備しています…",
		startAt: at, retryAt: at, pauseRequested: paused,
		showComments: true, displayPending: true, commentNotice: "コメントを読み込んでいます…", tagNotice: "タグを読み込んでいます…",
	}
}

func (n *nativePlayer) failStream(message string) {
	traceNativeFailure58(message)
	n.cancelStartMetrics()
	n.danmaku.prewarm.reset()
	n.scrub.Cancel()
	if n.startAt > 0 {
		n.retryAt = n.startAt
	}
	n.retryPaused = n.pauseRequested
	if n.stream != nil {
		n.retryPaused = n.stream.Paused()
		n.pauseRequested = n.retryPaused
		if at, ok := n.stream.ConfirmedPosition(); ok {
			n.retryAt, n.handoffKnown = at, true
		}
	}
	if n.relay != nil {
		if reason := n.relay.lastFailure.Load(); reason != nil {
			message += " 中継で記録した直近のエラーは「" + *reason + "」です。"
		}
		n.relay = nil
	}
	n.cancel()
	if n.stream != nil {
		n.stream.Close()
		n.stream = nil
	}
	n.status = message + " 同じモードで再試行するか、公式 WebView で開き直してください。"
}

func nativeDecoderFailure(message string, err error) string {
	var failure interface{ MediaFoundationCodes() (uint32, uint32) }
	if errors.As(err, &failure) {
		code, extended := failure.MediaFoundationCodes()
		message += fmt.Sprintf(" (Media Foundation %d, 0x%08X)", code, extended)
	}
	return message
}

// A startup deadline only requests a view rebuild. The current player checks
// it on that frame, after any visibility change, so an old deadline cannot
// close a replacement stream.
func (n *nativePlayer) startExpired(c *ui.Context) bool {
	elapsed, hidden := c.WindowVisibleTime()
	if n.startDeadline == 0 {
		n.startDeadline = elapsed + nativeStartTimeout
	}
	if hidden {
		return false
	}
	remaining := n.startDeadline - elapsed
	if remaining <= 0 {
		return true
	}
	c.After(remaining)
	return false
}

func (n *nativePlayer) installComments(blocked map[commentAuthor]bool) {
	if data := n.stagedComments; data != nil && n.stream.Ready() && !n.stream.Preparing() {
		n.stagedComments = nil
		n.allComments, n.allCues, n.commentNotice = data.rows, data.cues, data.notice
		n.filteredCues = nil
		clear(n.danmaku.layouts) // row indices belong to one response
		if w := n.startMetrics; w != nil && w.source != data {
			n.cancelStartMetrics()
		}
		n.filterCommentNG(blocked)
	}
}

func readPlaybackCookie(list func(mygo.CookieFilter) ([]mygo.Cookie, error), now time.Time) (*http.Cookie, error) {
	// Query the app's own WebView2 profile, not an external browser.
	values, err := list(mygo.CookieFilter{URL: home + "api/watch/v3/sm9", Name: "user_session"})
	if err != nil {
		return nil, errSignIn
	}
	for _, value := range values {
		if value.Name != "user_session" || !value.Secure || value.Domain != ".nicovideo.jp" ||
			(!value.Expires.IsZero() && !value.Expires.After(now)) {
			continue
		}
		c := &http.Cookie{Name: value.Name, Value: value.Value, Secure: true, HttpOnly: true}
		if c.Value != "" && c.Valid() == nil {
			return c, nil
		}
	}
	return nil, errSignIn
}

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
	t := c.Theme()
	w, h := c.Size()
	b.applyPendingCommentNG(n)
	if s := n.stream; n.restorePlaybackRate != 0 && s != nil && s.Ready() && !s.Preparing() && s.Err() == nil {
		n.applyRestoredPlaybackRate()
	}
	ui.Column(c).Fill().Background(t.Surface).Children(func() {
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
					n.showComments = !n.showComments
					n.danmaku.prewarm.reset()
					b.nativeDisplay.Danmaku = "hide"
					if n.showComments {
						b.nativeDisplay.Danmaku = "show"
						b.fetchVisibleNativeComments(p, n)
					} else {
						clear(n.danmaku.layouts)
					}
					b.saveNativeDisplay()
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
		s := n.stream
		if s != nil {
			switch decodeErr := s.Err(); {
			case decodeErr != nil:
				message := "Windows の動画再生機能で最初の映像を準備できませんでした。"
				if s.Ready() && !s.Preparing() {
					message = "Windows の動画再生機能で再生が止まりました。"
				}
				n.failStream(nativeDecoderFailure(message, decodeErr))
			case (s.Preparing() || !s.Ready()) && n.startExpired(c):
				if s.Ready() {
					n.failStream("最初の映像を取得しましたが、表示が完了しませんでした。")
				} else {
					n.failStream("制限時間内に最初の映像を取得できませんでした。")
				}
			}
			s = n.stream
		}
		if s == nil {
			ui.Column(c).Grow(1).FillWidth().Padding(20).Justify(ui.Center).Children(func() {
				ui.Text(c, n.status).Role(ui.RoleStatus).Wrap()
				if !n.loadingStream && ui.Button(c, "独自プレーヤーで再試行").Clicked() {
					go mygo.RunOnMain(func() {
						if !b.closed && b.player == p && p.native == n {
							route := routeFor(p.target)
							b.loadNativePlayerQuality(p, route, n.quality, b.captureNativeQuality(n, route))
						}
					})
				}
			})
			return
		}
		duration := s.Duration()
		if s.Ready() && !s.Preparing() {
			n.installComments(b.commentNG.blocked)
			if n.startAt > 0 && duration > 0 {
				n.seek(min(n.startAt, duration), "startup")
				n.startAt = 0
			}
			if !n.recorded {
				n.recorded = b.recordVideo(p, p.target, p.title)
			}
		}
		current, confirmed := s.ConfirmedPosition()
		if confirmed {
			n.retryAt, n.handoffKnown = current, true
		} else {
			current = s.Position()
		}
		// Reuse the position already sampled for video and controls. The
		// share button samples again only when it is activated.
		n.sharePositionInvalid = !validPlayerShareTime(current.Seconds())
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
				ui.Text(c, formatPlaybackTime(displayAt)+" / "+formatPlaybackDuration(duration))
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
	})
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
	slider := ui.ScrubSlider(c, &seconds, 0, duration.Seconds(), scrub).Grow(1).MinWidth(50).Label("再生位置").Value(formatPlaybackTime(current)).Disabled(preparing).KeyboardStep(5, 30)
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

func formatPlaybackDuration(d time.Duration) string {
	if d <= 0 {
		return "—"
	}
	return formatPlaybackTime(d)
}

func (n *nativePlayer) seek(at time.Duration, source string) {
	n.startMetricsAllowed = false
	n.cancelStartMetrics()
	n.danmaku.prewarm.reset()
	n.scrub.Cancel()
	if n.stream != nil {
		traceSeek58(at, source)
		n.stream.Seek(at)
		n.follow.positioned = false
	}
}

func (n *nativePlayer) togglePlayback() {
	n.cancelStartMetrics()
	n.danmaku.prewarm.reset()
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
				picture := videoBounds(r, vw, vh)
				return x >= picture.X && x < picture.X+picture.W && y >= picture.Y && y < picture.Y+picture.H
			}).Cursor(ui.CursorPointer)
			if view.Clicked() {
				n.togglePlayback()
			}
		}
		if !n.showComments || !s.Ready() || s.Preparing() || len(n.comments) == 0 {
			if n.showComments && s.Preparing() && n.stagedComments != nil {
				view.DrawOver(func(painter *ui.Painter, r ui.Rect) {
					if n.stream == s && s.Preparing() {
						n.startViewport = r
						n.startWindowWidth, n.startWindowHeight = windowW, windowH
						n.prepareStartMetrics(startView(r, vw, vh, painter.Scale(), n.danmaku.fontSize), blocked)
					}
				})
			}
			n.danmaku.prewarm.reset()
			return
		}
		canPrepare := s.Playing() && !s.Buffering()
		if !canPrepare {
			n.danmaku.prewarm.reset()
		}
		ms := current.Milliseconds()
		r := n.commentViewport
		var start *danmakuStartBatch
		if n.startMetrics != nil {
			if ui.CanMeasureSystemTextApart() {
				start = n.useStartMetrics(startView(r, vw, vh, c.RenderScale(), n.danmaku.fontSize), current)
			} else {
				n.cancelStartMetrics()
			}
		}
		n.danmaku.drawWithStartMetrics(c, danmakuBounds(r, videoBounds(r, vw, vh)), n.comments, ms, start)
		if start != nil && len(start.entries) == 0 {
			n.cancelStartMetrics()
		}
		revision, frame := n.danmaku.prewarm.revision, c.Now()
		// Prepare after building the current overlay, using the rectangle
		// resolved by layout and only during ordinary playback.
		view.DrawOver(func(painter *ui.Painter, r ui.Rect) {
			r.X, r.Y = 0, 0
			if n.commentViewport != r {
				n.commentViewport = r
				c.Invalidate()
			}
			if canPrepare && n.stream == s && n.showComments && s.Playing() && !s.Preparing() && !s.Buffering() {
				n.danmaku.prepareFrameWithStart(danmakuBounds(r, videoBounds(r, vw, vh)), painter.Scale(), n.comments, ms, frame, revision, start)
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

func formatPlaybackTime(d time.Duration) string {
	s := int(max(0, d) / time.Second)
	if s >= 3600 {
		var buf [24]byte
		text := strconv.AppendInt(buf[:0], int64(s/3600), 10)
		text = appendClockField(text, s/60%60)
		return string(appendClockField(text, s%60))
	}
	return formatMinutes(s)
}

// Catalog lengths keep total minutes even for videos longer than one hour.
func formatMinutes(s int) string {
	var buf [24]byte
	return string(appendClockField(strconv.AppendInt(buf[:0], int64(s/60), 10), s%60))
}

func appendClockField(dst []byte, n int) []byte {
	return append(dst, ':', '0'+byte(n/10), '0'+byte(n%10))
}

func videoBounds(r ui.Rect, w, h int) ui.Rect {
	if w <= 0 || h <= 0 || r.W <= 0 || r.H <= 0 {
		return r
	}
	scale := min(r.W/float32(w), r.H/float32(h))
	width, height := float32(w)*scale, float32(h)*scale
	return ui.Rect{X: r.X + (r.W-width)/2, Y: r.Y + (r.H-height)/2, W: width, H: height}
}
