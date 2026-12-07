package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
)

// TODO(mygo 1.0): ui.SliderScrub is not in 1.0: see docs/ui/migration.md
// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
type nativePlayer struct {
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
	commentList           ui.ListState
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
	n.quality, n.qualityRestore = quality, restore
	if restore != nil {
		restore.apply(n)
	}
	p.native, p.target = n, route.target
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
				if n.stream.PrepareStart(n.startAt) {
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
func (n *nativePlayer) startExpired() bool {
	c := ui.Current()
	// TODO(mygo 1.0): c.WindowVisibleTime is not in 1.0's *ui.Context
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
	// TODO(mygo 1.0): c.After(d) asked for a frame later; c.After(d, fn) runs fn then (returning a cancel func): change state in fn
	c.After(remaining)
	return false
}

func (n *nativePlayer) installComments(blocked map[commentAuthor]bool) {
	if data := n.stagedComments; data != nil && n.stream.Ready() && !n.stream.Preparing() {
		n.stagedComments = nil
		n.allComments, n.allCues, n.commentNotice = data.rows, data.cues, data.notice
		n.filteredCues = nil
		n.applyCommentNG(blocked)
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

func (b *browser) drawPlayer(p *playerWindow) {
	c := ui.Current()
	c.SetTheme(p.themeCache.theme(c.Theme()))
	n := p.native
	if n == nil {
		p.draw(func(mode playbackMode) { b.recoverPlayer(p, mode) })
		return
	}
	if n.displayPending {
		b.applyNativeDisplay(n, c.Preferences().ReduceMotion)
		n.displayPending = false
		b.fetchVisibleNativeComments(p, n)
	}

	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	w, h := c.Size()
	b.applyPendingCommentNG(n)
	if s := n.stream; n.restorePlaybackRate != 0 && s != nil && s.Ready() && !s.Preparing() && s.Err() == nil {
		n.applyRestoredPlaybackRate()
	}
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Palette.Surface)).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if p.progressSaveNotice != "" {
			ui.Text(p.progressSaveNotice).Role(ui.RoleStatus)
		}
		// TODO(mygo 1.0): .MaxHeight(h * 0.15) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.ScrollView().Key("player-toolbar").Style(style.Width(style.Fill), style.MaxHeight(h*0.15), style.NoShrink(true)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Padding(8, 12), style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
				ui.Text("独自プレーヤー（試験版）").Style(style.FontWeight(style.Bold))
				b.drawNativeQuality(p, n, b.switchNativeQuality)
				n.drawPlaybackRate()
				fullscreen := "全画面"
				if p.win != nil && p.win.IsFullScreen() {
					fullscreen = "全画面を解除"
				}
				fullscreenButton := ui.Button(fullscreen).Tooltip("F11: 全画面切替 / Esc: 解除").Disabled(p.win == nil)
				if playerToggleButton(fullscreenButton) {
					p.win.ToggleFullScreen()
				}
				// TODO(mygo 1.0): this handler changes n.showKeys, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button("操作キー").Checked(n.showKeys).OnClick(func() {
					n.showKeys = !n.showKeys
				})
				ui.Button("公式 WebView で開く").OnClick(func() {
					b.openPlayerMode(p.target, webPlayback)
				})
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if n.stream != nil && ui.Button("弾幕を表示").Checked(n.showComments).Clicked() {
					n.showComments = !n.showComments
					n.danmaku.prewarm.reset()
					b.nativeDisplay.Danmaku = "hide"
					if n.showComments {
						b.nativeDisplay.Danmaku = "show"
						b.fetchVisibleNativeComments(p, n)
					}
					b.saveNativeDisplay()
				}
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if n.stream != nil && ui.Button("コメント一覧").Checked(!n.hideCommentPanel).Clicked() {
					n.hideCommentPanel = !n.hideCommentPanel
					if !n.hideCommentPanel {
						b.fetchVisibleNativeComments(p, n)
					}
					b.nativeDisplay.HideComments = n.hideCommentPanel
					b.saveNativeDisplay()
					n.follow.positioned = false
				}
				p.drawNativeSharing(n)
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if n.loadingStream {
					label := "一時停止"
					if n.pauseRequested {
						label = "再生"
					}
					if playerToggleButton(ui.Button(label).Tooltip("Space: 再生・一時停止")) {
						n.pauseRequested = !n.pauseRequested
					}
				}
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if n.showKeys {
				ui.Text("Space: 再生・一時停止 / M: ミュート / F11: 全画面切替 / Esc: 全画面解除。フォーカス中のボタン・コメント一覧・メニュー・スライダーの操作を優先します。")
			}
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
		if n.playbackRateNotice != "" {
			ui.Text(n.playbackRateNotice).Role(ui.RoleStatus)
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
			case (s.Preparing() || !s.Ready()) && n.startExpired():
				if s.Ready() {
					n.failStream("最初の映像を取得しましたが、表示が完了しませんでした。")
				} else {
					n.failStream("制限時間内に最初の映像を取得できませんでした。")
				}
			}
			s = n.stream
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if s == nil {
			ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Padding(20), style.Justify(style.Center)).Children(func() {
				ui.Text(n.status).Role(ui.RoleStatus)
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				if !n.loadingStream && ui.Button("独自プレーヤーで再試行").Clicked() {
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
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if compact {
			body = ui.Column()
		} else {
			body = ui.Row()
		}
		body.FillWidth().Grow(1).MinHeight(0).Gap(8).Padding(0, 8).AlignItems(style.Stretch).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0)).Children(func() {
				b.drawNativeVideoInfo(n, h, p.previousViewAt)
				drawNativeVideo(n, current)
			})
			if n.hideCommentPanel {
				return
			}
			panel := ui.Column().Style(style.Padding(6, 8), style.Gap(5), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Radius(6), style.Background(style.Palette.Background))
			if compact {
				commentsHeight := h * 0.21
				if h < 520 {
					commentsHeight = h * 0.16
				}
				// TODO(mygo 1.0): .FillWidth is an attribute now: put s.FillWidth(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Shrink is an attribute now: put s.Shrink(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Height is an attribute now: put s.Height(…) in the element's Style, given a signal or a function of the state
				panel.Height(min(144, commentsHeight)).Shrink(0).FillWidth()
			} else {
				// TODO(mygo 1.0): .FillHeight is an attribute now: put s.FillHeight(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Width is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
				panel.Width(max(246, min(340, w*0.30))).FillHeight()
			}
			panel.Children(func() { b.drawNativeComments(n, current) })
		})
		// TODO(mygo 1.0): .MaxHeight(h * 0.15) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.ScrollView().Key("player-controls").Style(style.Width(style.Fill), style.MaxHeight(h*0.15), style.NoShrink(true)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Padding(8, 12), style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
				label := "再生"
				if s.Playing() {
					label = "一時停止"
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if playerToggleButton(ui.Button(label).Tooltip("Space: 再生・一時停止")) {
					n.togglePlayback()
				}
				if target, changed := drawNativeSeekSlider(current, duration, s.Preparing(), &n.scrub); changed {
					n.seek(target, "slider-adjustment")
				}
				displayAt := current
				if preview, ok := n.scrub.Preview(); ok {
					displayAt = time.Duration(preview * float64(time.Second))
				}
				ui.Text(formatPlaybackTime(displayAt) + " / " + formatPlaybackDuration(duration))
				volume := s.Volume() * 100
				// TODO(mygo 1.0): ui.Slider takes a signal in 1.0, not a pointer: keep volume in a *ui.Signal and pass it
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if ui.Slider(&volume, 0, 100).Step(1).Style(style.Width(94)).Label("音量").Changed() {
					b.nativeVolume = volume
					s.SetVolume(volume / 100)
					b.saveNativeAudio()
				}
				ui.Textf("音量 %d%%", int(volume+0.5)).Style(style.Width(68), style.TextAlign(style.End))
				mute := "ミュート"
				if s.Muted() {
					mute = "ミュート解除"
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if playerToggleButton(ui.Button(mute).Tooltip("M: ミュート切替")) {
					b.toggleNativeMute(s)
				}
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
	if !c.FocusTakesText() && !n.commentList.FocusWithin() {
		if playerToggleShortcut(ui.KeySpace) {
			if n.stream != nil {
				n.togglePlayback()
			} else if n.loadingStream {
				n.pauseRequested = !n.pauseRequested
			}
		}
		if n.stream != nil && playerToggleShortcut(ui.KeyM) {
			b.toggleNativeMute(n.stream)
		}
	}
	if p.win != nil {
		if playerToggleShortcut(ui.KeyF11) {
			p.win.ToggleFullScreen()
		}
		if p.win.IsFullScreen() && playerToggleShortcut(ui.KeyEscape) {
			p.win.SetFullScreen(false)
		}
	}
	// Process keyboard, comment and playback actions before a pointer release
	// can commit, so an action in the same frame can supersede the preview.
	// TODO(mygo 1.0): c.WindowActive() returns a ui.Reader[bool] in 1.0: read it with Get in a binding to follow it
	if !c.WindowActive() || p.native != n || n.stream == nil || n.stream.Preparing() {
		n.scrub.Cancel()
	} else if seconds, released := n.scrub.Commit(); released {
		if duration := n.stream.Duration(); duration > 0 {
			n.seek(min(time.Duration(seconds*float64(time.Second)), duration), "slider-release")
		}
	}
}

// TODO(mygo 1.0): ui.SliderScrub is not in 1.0: see docs/ui/migration.md
func drawNativeSeekSlider(current, duration time.Duration, preparing bool, scrub *ui.SliderScrub) (time.Duration, bool) {
	c := ui.Current()
	// TODO(mygo 1.0): c.WindowActive() returns a ui.Reader[bool] in 1.0: read it with Get in a binding to follow it
	if preparing || duration <= 0 || !c.WindowActive() {
		scrub.Cancel()
	}
	if duration <= 0 {
		return 0, false
	}
	seconds := current.Seconds()
	// TODO(mygo 1.0): ui.ScrubSlider takes a signal in 1.0, not a pointer: keep seconds in a *ui.Signal and pass it
	// TODO(mygo 1.0): .KeyboardStep is not in 1.0: see docs/ui/migration.md
	// TODO(mygo 1.0): ui.ScrubSlider is not in 1.0: see docs/ui/migration.md
	slider := ui.ScrubSlider(&seconds, 0, duration.Seconds(), scrub).Style(style.Grow(1), style.MinWidth(50)).Label("再生位置").Value(formatPlaybackTime(current)).Tooltip("矢印: 5秒移動 / Page Up・Down: 30秒移動 / Home・End: 先頭・末尾").Disabled(preparing).KeyboardStep(5, 30)
	traceSeekSlider58(slider)
	// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
	changed := slider.Changed()
	return time.Duration(seconds * float64(time.Second)), changed
}

func playerToggleShortcut(key ui.Key) bool {
	c := ui.Current()
	// TODO(mygo 1.0): c.Shortcut is gone: use ui.Shortcut(mods, key, func() { … })
	return c.Shortcut(0, key) && !c.ShortcutRepeated()
}

func playerToggleButton(button ui.Element) bool {
	// Handle activation keys before the button turns them into clicks.
	c := ui.Current()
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
	n.danmaku.prewarm.reset()
	n.scrub.Cancel()
	if n.stream != nil {
		traceSeek58(at, source)
		n.stream.Seek(at)
		n.follow.positioned = false
	}
}

func (n *nativePlayer) togglePlayback() {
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

func drawNativeVideo(n *nativePlayer, current time.Duration) {
	c := ui.Current()
	s := n.stream
	ui.Box().Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0)).Children(func() {
		vw, vh := s.Size()
		view := ui.Video(s).Fit(ui.Contain).Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.RGB(0, 0, 0)))
		if s.Ready() && vw > 0 && vh > 0 {
			// TODO(mygo 1.0): .Cursor is an attribute now: put s.Cursor(…) in the element's Style, given a signal or a function of the state
			view.HitTest(func(x, y float32, r ui.Rect) bool {
				picture := videoBounds(r, vw, vh)
				return x >= picture.X && x < picture.X+picture.W && y >= picture.Y && y < picture.Y+picture.H
			}).Cursor(style.CursorPointer)
			view.OnClick(func() {
				n.togglePlayback()
			})
		}
		if !n.showComments || !s.Ready() || s.Preparing() || len(n.comments) == 0 {
			n.danmaku.prewarm.reset()
			return
		}
		canPrepare := s.Playing() && !s.Buffering()
		if !canPrepare {
			n.danmaku.prewarm.reset()
		}
		ms := current.Milliseconds()
		r := n.commentViewport
		n.danmaku.draw(danmakuBounds(r, videoBounds(r, vw, vh)), n.comments, ms)
		revision, frame := n.danmaku.prewarm.revision, c.Now()
		// Prepare after building the current overlay, using the rectangle
		// resolved by layout and only during ordinary playback.
		view.DrawOver(func(painter *ui.Painter, r ui.Rect) {
			r.X, r.Y = 0, 0
			if n.commentViewport != r {
				n.commentViewport = r
				// TODO(mygo 1.0): c.Invalidate is gone: change a signal, and what reads it updates (from a goroutine, in c.Post)
				c.Invalidate()
			}
			if canPrepare && n.stream == s && n.showComments && s.Playing() && !s.Preparing() && !s.Buffering() {
				n.danmaku.prepareFrame(danmakuBounds(r, videoBounds(r, vw, vh)), painter.Scale(), n.comments, ms, frame, revision)
			}
		})
	})
}

func (b *browser) drawNativeVideoInfo(n *nativePlayer, height float32, previousView time.Time) {
	// Cap each band against the window height even when controls wrap at large
	// text sizes. The video gets the remaining space.
	infoHeight, overviewHeight := height*0.17, height*0.18
	if height < 520 {
		// At the smallest size the metadata and overview remain scrollable.
		// Leave room for the video even when both are open and text wraps.
		infoHeight, overviewHeight = height*0.13, height*0.13
	}
	ui.ScrollView().Key("video-info").Style(style.Width(style.Fill), style.MaxHeight(min(110, infoHeight)), style.NoShrink(true)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Gap(4), style.Padding(3, 0)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(6), style.Align(style.Center)).Children(func() {
				label := "概要欄を表示"
				if n.showOverview {
					label = "概要欄を非表示"
				}
				// TODO(mygo 1.0): this handler changes n.showOverview, b.nativeDisplay.ShowOverview, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button(label).Key("overview-toggle").Checked(n.showOverview).OnClick(func() {
					n.showOverview = !n.showOverview
					b.nativeDisplay.ShowOverview = n.showOverview
					b.saveNativeDisplay()
				})
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if p := n.publisher; p != (videoPublisher{}) {
					if p.name != "" {
						ui.Text(p.name).Style(style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(220), style.MinWidth(0)).Focusable().Tooltip(p.name)
					}
					// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
					if p.videos != "" && ui.Button("投稿動画").Label(p.linkLabel()).Clicked() {
						b.browseInMain(p.videos)
					}
					// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
					if target := p.seriesURL(); target != "" && ui.Button("シリーズ").Clicked() {
						b.browseInMain(target)
					}
				}
				if !n.showOverview {
					drawPreviousView(previousView)
				}
				s := n.stream
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if status := nativeWaitStatus(s.Ready(), s.Preparing(), s.Buffering()); status != "" {
					ui.Text(status).Role(ui.RoleStatus)
				}
			})
			if n.tagNotice != "" {
				b.drawVideoTags(n.tags, n.tagNotice)
			}
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if n.tagFailed && ui.Button("タグを再取得").Disabled(n.tagLoading).Clicked() {
				b.fetchNativeTags(b.player, n)
			}
		})
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if n.showOverview {
		ui.ScrollView().Key("overview").Style(style.Width(style.Fill), style.MaxHeight(min(160, overviewHeight)), style.NoShrink(true)).Focusable().Label("概要欄").Children(func() {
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
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}
func videoBounds(r ui.Rect, w, h int) ui.Rect {
	if w <= 0 || h <= 0 || r.W <= 0 || r.H <= 0 {
		return r
	}
	scale := min(r.W/float32(w), r.H/float32(h))
	width, height := float32(w)*scale, float32(h)*scale
	return ui.Rect{X: r.X + (r.W-width)/2, Y: r.Y + (r.H-height)/2, W: width, H: height}
}
