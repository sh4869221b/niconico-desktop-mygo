package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
)

// TODO(mygo 1.0): ui.SliderScrub is not in 1.0: see docs/ui/migration.md
// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
type nativePlayer struct {
	ngNoticeSignal   *ui.Signal[string]
	metadataRevision *ui.Signal[uint64]
	qualityControl   ui.Element
	focusQuality     bool

	cancel                context.CancelFunc
	stream                *ui.VideoPlayer
	relay                 *hlsRelay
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
	commentList           *ui.ListElement[int, int]
	danmakuRevision       *ui.Signal[uint64]
	commentItems          *ui.Signal[[]int]
	commentSelection      *ui.Signal[int]
	commentManual         *ui.Signal[bool]
	commentManage         *ui.Signal[bool]
	commentScroll         *ui.ScrollState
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
	rateNotice            *ui.Signal[string]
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
		p.updateNativeView()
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
	p.updateNativeView()
	p.win.SetTitle(appName + " ・ 独自プレーヤー")
	// TODO(mygo 1.0): w.Invalidate() only repaints in 1.0, and runs no view again: keep what the view shows in signals, and set them (from a goroutine, in c.Post or w.Update)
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
			p.updateNativeView()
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

type nativeViewState struct {
	revision uint64
	attempt  *nativePlayer
	stream   *ui.VideoPlayer
	loading  bool
}

func (p *playerWindow) refreshNativeView() {
	if p.nativeView != nil {
		state := p.nativeView.Peek()
		state.revision++
		p.nativeView.Set(state)
	}
}

func (p *playerWindow) updateNativeView() {
	if p.nativeView == nil {
		return
	}
	state := nativeViewState{attempt: p.native, revision: p.nativeView.Peek().revision}
	if p.native != nil {
		state.stream, state.loading = p.native.stream, p.native.loadingStream
	}
	p.nativeView.Set(state)
}

func (b *browser) drawPlayer(p *playerWindow) {
	c := ui.Current()
	if p.nativeView == nil {
		p.nativeView = ui.NewSignal(nativeViewState{})
	}
	p.updateNativeView()
	ui.Themed(func() *ui.Theme { return p.themeCache.theme(c.Theme()) }).Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.DynamicOn(p.nativeView.Get, func(state nativeViewState) {
			if state.attempt == nil {
				p.draw(func(mode playbackMode) { b.recoverPlayer(p, mode) })
				return
			}
			b.drawNativePlayer(p, state.attempt, c)
		})
	})
}

func (b *browser) drawNativePlayer(p *playerWindow, n *nativePlayer, c *ui.Context) {
	if n.displayPending {
		b.applyNativeDisplay(n, c.Preferences().ReduceMotion)
		n.displayPending = false
		b.fetchVisibleNativeComments(p, n)
	}

	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	size := c.Size()
	height := func() float32 { return size.Get().Height }
	b.applyPendingCommentNG(n)
	if s := n.stream; n.restorePlaybackRate != 0 && s != nil && s.Ready() && !s.Preparing() && s.Err() == nil {
		n.applyRestoredPlaybackRate()
	}
	showKeys := ui.NewSignal(n.showKeys)
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Palette.Surface)).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if p.progressSaveNotice != "" {
			ui.Text(p.progressSaveNotice).Role(ui.RoleStatus)
		}
		// TODO(mygo 1.0): .MaxHeight(h * 0.15) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.ScrollView().Key("player-toolbar").Style(style.Width(style.Fill), style.MaxHeight(func() float32 { return height() * 0.20 }), style.NoShrink(true)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Padding(8, 12), style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
				ui.Text("独自プレーヤー（試験版）").Style(style.FontWeight(style.Bold))
				b.drawNativeQuality(p, n, b.switchNativeQuality)
				n.drawPlaybackRate()
				fullscreen := "全画面"
				if p.win != nil && p.win.IsFullScreen() {
					fullscreen = "全画面を解除"
				}
				fullscreenButton := ui.Button(fullscreen).Tooltip("F11: 全画面切替 / Esc: 解除").Disabled(p.win == nil)
				playerToggleButton(fullscreenButton, func() {
					if p.win != nil {
						p.win.ToggleFullScreen()
					}
				})
				// TODO(mygo 1.0): this handler changes n.showKeys, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button("操作キー").Checked(showKeys).OnClick(func() {
					n.showKeys = !showKeys.Peek()
					showKeys.Set(n.showKeys)
				})
				ui.Button("公式 WebView で開く").OnClick(func() {
					b.openPlayerMode(p.target, webPlayback)
				})
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if n.stream != nil {
					ui.Button("弾幕を表示").Checked(n.showComments).OnClick(func() {
						n.showComments = !n.showComments
						n.danmaku.prewarm.reset()
						b.nativeDisplay.Danmaku = "hide"
						if n.showComments {
							b.nativeDisplay.Danmaku = "show"
							b.fetchVisibleNativeComments(p, n)
						} else {
							clear(n.danmaku.layouts)
							n.cancelStartMetrics()
						}
						b.saveNativeDisplay()
						p.refreshNativeView()
					})
				}
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if n.stream != nil {
					ui.Button("コメント一覧").Checked(!n.hideCommentPanel).OnClick(func() {
						n.hideCommentPanel = !n.hideCommentPanel
						if !n.hideCommentPanel {
							b.fetchVisibleNativeComments(p, n)
						}
						b.nativeDisplay.HideComments = n.hideCommentPanel
						b.saveNativeDisplay()
						n.follow.positioned = false
						p.refreshNativeView()
					})
				}
				p.drawNativeSharing(n)
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if n.loadingStream {
					label := "一時停止"
					if n.pauseRequested {
						label = "再生"
					}
					playerToggleButton(ui.Button(label).Tooltip("Space: 再生・一時停止"), func() { n.pauseRequested = !n.pauseRequested; p.refreshNativeView() })
				}
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			ui.Show(showKeys, func() {
				ui.Text("Space: 再生・一時停止 / M: ミュート / F11: 全画面切替 / Esc: 全画面解除。フォーカス中のボタン・コメント一覧・メニュー・スライダーの操作を優先します。")
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if b.nativeDisplayNotice != "" {
				ui.Text(b.nativeDisplayNotice).Role(ui.RoleStatus)
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if b.nativeQualityNotice != "" {
				ui.Text(b.nativeQualityNotice).Role(ui.RoleStatus)
			}
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if n.rateNotice == nil {
			n.rateNotice = ui.NewSignal(n.playbackRateNotice)
		}
		ui.Show(func() bool { return n.rateNotice.Get() != "" }, func() {
			ui.Text(n.rateNotice).Role(ui.RoleStatus)
		})
		s := n.stream
		if s != nil {
			switch decodeErr := s.Err(); {
			case decodeErr != nil:
				message := "Windows の動画再生機能で最初の映像を準備できませんでした。"
				if s.Ready() && !s.Preparing() {
					message = "Windows の動画再生機能で再生が止まりました。"
				}
				n.failStream(nativeDecoderFailure(message, decodeErr))
			}
			watchVisibleDeadline(c, nativeStartTimeout, func() bool {
				return p.native == n && n.stream == s && (s.Preparing() || !s.Ready())
			}, func() {
				if s.Ready() {
					n.failStream("最初の映像を取得しましたが、表示が完了しませんでした。")
				} else {
					n.failStream("制限時間内に最初の映像を取得できませんでした。")
				}
				p.updateNativeView()
			})
			s = n.stream
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if s == nil {
			ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Padding(20), style.Justify(style.Center)).Children(func() {
				ui.Text(n.status).Role(ui.RoleStatus)
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				if !n.loadingStream {
					ui.Button("独自プレーヤーで再試行").OnClick(func() {
						go mygo.RunOnMain(func() {
							if !b.closed && b.player == p && p.native == n {
								route := routeFor(p.target)
								b.loadNativePlayerQuality(p, route, n.quality, b.captureNativeQuality(n, route))
							}
						})
					})
				}
			})
			return
		}
		ui.Watch(func() bool { return s.Ready() && !s.Preparing() }, func(ready, _ bool) {
			if ready && p.native == n && n.stream == s {
				n.installComments(b.commentNG.blocked)
			}
		})
		type playbackReady struct {
			ready    bool
			duration time.Duration
		}
		ui.Watch(func() playbackReady {
			return playbackReady{s.Ready() && !s.Preparing(), s.Duration()}
		}, func(state, _ playbackReady) {
			if !state.ready || p.native != n || n.stream != s {
				return
			}
			n.installComments(b.commentNG.blocked)
			if n.startAt > 0 && state.duration > 0 {
				n.seek(min(n.startAt, state.duration), "startup")
				n.startAt = 0
			}
			if n.restorePlaybackRate != 0 && s.Err() == nil {
				n.applyRestoredPlaybackRate()
			}
			if !n.recorded {
				n.recorded = b.recordVideo(p, p.target, p.title)
			}
		})
		ui.Watch(func() struct {
			at    time.Duration
			ended bool
		} {
			return struct {
				at    time.Duration
				ended bool
			}{s.Position(), s.Ended()}
		}, func(_, _ struct {
			at    time.Duration
			ended bool
		}) {
			if p.native != n || n.stream != s {
				return
			}
			if at, confirmed := s.ConfirmedPosition(); confirmed {
				n.retryAt, n.handoffKnown = at, true
			}
			n.sharePositionInvalid = !validPlayerShareTime(s.Position().Seconds())
			b.recordPlaybackProgress(p, c.Now(), false)
		})
		body := ui.Column().Style(style.Direction(func() style.Axis {
			if size.Get().Width < 780 {
				return style.Vertical
			}
			return style.Horizontal
		}))
		body.Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0), style.Gap(8), style.Padding(0, 8), style.Align(style.Stretch)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0)).Children(func() {
				ui.DynamicOn(n.metadataState().Get, func(uint64) {
					b.drawNativeVideoInfo(n, height, p.previousViewAt)
				})
				b.drawNativeVideo(n)
			})
			if n.hideCommentPanel {
				return
			}
			panel := ui.Column().Style(style.Padding(6, 8), style.Gap(5), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Radius(6), style.Background(style.Palette.Background))
			panel.Style(style.Dynamic(func() style.Attr {
				window := size.Get()
				if window.Width < 780 {
					fraction := float32(0.21)
					if window.Height < 520 {
						fraction = 0.16
					}
					return style.Of(style.Height(min(144, window.Height*fraction)), style.NoShrink(true), style.Width(style.Fill))
				}
				return style.Of(style.Width(max(246, min(340, window.Width*0.30))), style.Height(style.Fill))
			}))
			panel.Children(func() { b.drawNativeComments(n, s.Position()) })
		})
		// TODO(mygo 1.0): .MaxHeight(h * 0.15) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.ScrollView().Key("player-controls").Style(style.Width(style.Fill), style.MaxHeight(func() float32 { return height() * 0.15 }), style.NoShrink(true)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Padding(8, 12), style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
				playerToggleButton(ui.Button(func() string {
					if s.IsPlaying() {
						return "一時停止"
					}
					return "再生"
				}).Tooltip("Space: 再生・一時停止"), n.togglePlayback)
				ui.DynamicOn(s.Duration, func(duration time.Duration) { drawNativeSeekSlider(p, n, s, duration) })
				ui.Text(func() string {
					at := s.Position()
					if preview, ok := n.scrub.Preview(); ok {
						at = time.Duration(preview * float64(time.Second))
					}
					return formatPlaybackTime(at) + " / " + formatPlaybackDuration(s.Duration())
				})
				volume := ui.NewSignal(s.Volume() * 100)
				ui.StepSlider(volume, 0, 100, 1).Style(style.Width(94)).Label("音量").OnChange(func() {
					b.nativeVolume = volume.Peek()
					s.SetVolume(volume.Peek() / 100)
					b.saveNativeAudio()
				})
				ui.Text(func() string { return "音量 " + strconv.Itoa(int(volume.Get()+0.5)) + "%" }).Style(style.Width(68), style.TextAlign(style.End))
				muted := ui.NewSignal(s.Muted())
				playerToggleButton(ui.Button(func() string {
					if muted.Get() {
						return "ミュート解除"
					}
					return "ミュート"
				}).Tooltip("M: ミュート切替"), func() { b.toggleNativeMute(s); muted.Set(s.Muted()) })

			})
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if b.nativeAudioNotice != "" {
			ui.Text(b.nativeAudioNotice).Role(ui.RoleStatus)
		}
	})
	// Drawing the video first synchronizes the engine's latest state. The
	// final frame can then record completion even if no next frame is scheduled.
	b.recordPlaybackProgress(p, c.Now(), false)
	canPlayShortcut := func() bool { return !c.FocusTakesText() && (n.commentList == nil || !n.commentList.FocusWithin()) }
	playerToggleShortcut(ui.KeySpace, func() {
		if !canPlayShortcut() {
			return
		}
		if n.stream != nil {
			n.togglePlayback()
		} else if n.loadingStream {
			n.pauseRequested = !n.pauseRequested
			p.refreshNativeView()
		}
	})
	playerToggleShortcut(ui.KeyM, func() {
		if n.stream != nil && canPlayShortcut() {
			b.toggleNativeMute(n.stream)
			p.refreshNativeView()
		}
	})
	if p.win != nil {
		playerToggleShortcut(ui.KeyF11, p.win.ToggleFullScreen)
		playerToggleShortcut(ui.KeyEscape, func() {
			if p.win.IsFullScreen() {
				p.win.SetFullScreen(false)
			}
		})
	}
}

func drawNativeSeekSlider(p *playerWindow, n *nativePlayer, stream *ui.VideoPlayer, duration time.Duration) {
	if duration <= 0 {
		n.scrub.Cancel()
		return
	}
	context := ui.Current()
	seconds := ui.NewSignal(stream.Position().Seconds())
	ui.Effect(func() {
		seconds.Set(stream.Position().Seconds())
		if !context.WindowActive().Get() || stream.Preparing() {
			n.scrub.Cancel()
		}
	})
	seek := func(at float64, source string) {
		if p.native == n && n.stream == stream && context.WindowActive().Get() && !stream.Preparing() {
			n.seek(min(time.Duration(at*float64(time.Second)), stream.Duration()), source)
		}
	}
	slider := ui.ScrubSlider(seconds, 0, duration.Seconds(), &n.scrub, 5, 30, func() {
		if at, released := n.scrub.Commit(); released {
			seek(at, "slider-release")
		}
	}).Style(style.Grow(1), style.MinWidth(50)).Label("再生位置").
		Tooltip("矢印: 5秒移動 / Page Up・Down: 30秒移動 / Home・End: 先頭・末尾").
		Disabled(func() bool { return stream.Preparing() }).
		OnChange(func() { seek(seconds.Peek(), "slider-adjustment") })
	traceSeekSlider58(slider)
}

func playerToggleShortcut(key ui.Key, action func()) {
	c := ui.Current()
	ui.Shortcut(0, key, func() {
		if !c.ShortcutRepeated() {
			action()
		}
	})
}

func playerToggleButton(button ui.Element, action func()) {
	button.OnClick(action).OnKey(func(ev ui.KeyEvent) bool {
		if ev.Mods != 0 || ev.Key != ui.KeySpace && ev.Key != ui.KeyEnter {
			return false
		}
		if !ev.Repeat {
			action()
		}
		return true
	})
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

func (b *browser) drawNativeVideo(n *nativePlayer) {
	size := ui.Current().Size()
	s := n.stream
	if n.danmakuRevision == nil {
		n.danmakuRevision = ui.NewSignal(uint64(0))
	}
	ui.Box().Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0)).Children(func() {
		view := ui.Video(s).Fit(ui.Contain).Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.RGB(0, 0, 0)))
		view.HitTest(func(x, y float32, r ui.Rect) bool {
			vw, vh := s.Size()
			if !s.Ready() || vw <= 0 || vh <= 0 {
				return false
			}
			picture := videoBounds(r, vw, vh)
			return x >= picture.X && x < picture.X+picture.W && y >= picture.Y && y < picture.Y+picture.H
		}).Style(style.Cursor(style.CursorPointer)).OnClick(n.togglePlayback)
		view.DrawOver(func(painter *ui.Painter, r ui.Rect) {
			if n.stream == s && n.showComments && s.Preparing() && n.stagedComments != nil {
				vw, vh := s.Size()
				n.startViewport = r
				n.prepareStartMetrics(startView(r, vw, vh, painter.Scale(), n.danmaku.fontSize), b.commentNG.blocked)
			}
			if n.stream != s || !n.showComments || !s.Ready() || s.Preparing() || len(n.comments) == 0 {
				n.danmaku.prewarm.reset()
				return
			}
			vw, vh := s.Size()
			current, confirmed := s.ConfirmedPosition()
			if !confirmed {
				current = s.Position()
			}
			ms := current.Milliseconds()
			n.commentViewport = ui.Rect{W: r.W, H: r.H}
			bounds := danmakuBounds(r, videoBounds(r, vw, vh))
			var start *danmakuStartBatch
			if n.startMetrics != nil {
				if ui.CanMeasureSystemTextApart() {
					start = n.useStartMetrics(startView(r, vw, vh, painter.Scale(), n.danmaku.fontSize), current)
				} else {
					n.cancelStartMetrics()
				}
			}
			n.danmaku.paintWithStart(painter, bounds, n.comments, ms, start)
			if start != nil && len(start.entries) == 0 {
				n.cancelStartMetrics()
			}
			if s.Playing() && !s.Buffering() {
				n.danmaku.prepareFrameWithStart(bounds, painter.Scale(), n.comments, ms, painter.Now(), n.danmaku.prewarm.revision, start)
				painter.RepaintAfter(time.Second / 60)
			} else {
				n.danmaku.prewarm.reset()
			}
		})
		ui.Watch(size.Get, func(_, _ ui.Size) {
			if s.Preparing() {
				n.cancelStartMetrics()
			}
		})
		ui.Watch(n.metadataState().Get, func(_, _ uint64) {
			if s.Preparing() {
				view.Repaint()
			}
		})
		ui.Watch(s.Position, func(_, _ time.Duration) { view.Repaint() })
		ui.Watch(n.danmakuRevision.Get, func(_, _ uint64) { view.Repaint() })
	})
}

func (b *browser) drawNativeVideoInfo(n *nativePlayer, height func() float32, previousView time.Time) {
	// Keep both bands scrollable and leave room for video on narrow windows.
	infoHeight := func() float32 {
		h := height()
		if h < 520 {
			return h * 0.13
		}
		return min(110, h*0.17)
	}
	overviewHeight := func() float32 {
		h := height()
		if h < 520 {
			return h * 0.13
		}
		return min(160, h*0.18)
	}
	ui.ScrollView().Key("video-info").Style(style.Width(style.Fill), style.MaxHeight(infoHeight), style.NoShrink(true)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Gap(4), style.Padding(3, 0)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(6), style.Align(style.Center)).Children(func() {
				label := "概要欄を表示"
				if n.showOverview {
					label = "概要欄を非表示"
				}
				// TODO(mygo 1.0): this handler changes n.showOverview, b.nativeDisplay.ShowOverview, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button(label).Key("overview-toggle").Checked(n.showOverview).OnClick(func() {
					n.showOverview = !n.showOverview
					n.metadataChanged()
					b.nativeDisplay.ShowOverview = n.showOverview
					b.saveNativeDisplay()
				})
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if p := n.publisher; p != (videoPublisher{}) {
					if p.name != "" {
						ui.Text(p.name).Style(style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(220), style.MinWidth(0)).Focusable().Tooltip(p.name)
					}
					// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
					if p.videos != "" {
						ui.Button("投稿動画").Label(p.linkLabel()).OnClick(func() { b.browseInMain(p.videos) })
					}
					// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
					if target := p.seriesURL(); target != "" {
						ui.Button("シリーズ").OnClick(func() { b.browseInMain(target) })
					}
				}
				if !n.showOverview {
					drawPreviousView(previousView)
				}
				s := n.stream
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				status := ui.NewMemo(func() string { return nativeWaitStatus(s.Ready(), s.Preparing(), s.Buffering()) })
				ui.Show(func() bool { return status.Get() != "" }, func() { ui.Text(status).Role(ui.RoleStatus) })
			})
			if n.tagNotice != "" {
				b.drawVideoTags(n.tags, n.tagNotice)
			}
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if n.tagFailed {
				ui.Button("タグを再取得").Disabled(n.tagLoading).OnClick(func() { b.fetchNativeTags(b.player, n) })
			}
		})
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if n.showOverview {
		ui.ScrollView().Key("overview").Style(style.Width(style.Fill), style.MaxHeight(overviewHeight), style.NoShrink(true)).Focusable().Label("概要欄").Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(6, 8), style.Background(style.Palette.Background)).Children(func() {
				drawPreviousView(previousView)
				if len(n.description) == 0 {
					ui.Text("概要はありません。")
				} else {
					b.drawDescription(n.description, n.descriptionSource)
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
