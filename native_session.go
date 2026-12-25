package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/sh4869221b/niconico-desktop-mygo/internal/delivery"
	"github.com/sh4869221b/niconico-mygo-shared/mygo"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui/video"
)

const nativeStartTimeout = 20 * time.Second

// A replacement, including one at a different quality for the same
// video, owns a new attempt. A window and video ID alone are insufficient.
func (b *browser) ownsNative(p *playerWindow, n *nativePlayer) bool {
	return !b.closed && p != nil && b.player == p && n != nil && p.native == n
}

func (p *playerWindow) stopNative() {
	if n := p.native; n != nil {
		// Close can dispatch callbacks. Revoke ownership before releasing it.
		p.native = nil
		n.releaseStream()
	}
}

func (n *nativePlayer) releaseStream() {
	n.danmaku.StopVideo()
	n.cancelStartMetrics()
	n.danmaku.Prewarm.Reset()
	n.scrub.Cancel()
	n.cancel()
	if n.stream != nil {
		s := n.stream
		n.stream = nil
		s.Close()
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

func (b *browser) loadNativePlayerQuality(p *playerWindow, route screenRoute, quality delivery.Quality, restore *nativeQualityState) {
	p.stopNative()
	ctx, cancel := context.WithCancel(context.Background())
	n := newNativeAttempt(route, route.startTime(), false, cancel)
	n.danmaku.SetFontSize(int(b.danmakuFontSize))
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
	go func() {
		opened, err := prepareNativeSource(ctx, route.key, session, quality)
		var accepted bool
		// RunOnMain waits for decoder setup. A stopped or superseded attempt
		// must release the relay even if the main loop has already exited.
		mygo.RunOnMain(func() {
			accepted = b.startNativeDecoder(p, n, ticket, opened, err)
		})
		if !accepted {
			cancel()
			return
		}
		if ctx.Err() != nil {
			return
		}
		_, _, description := plainDescription(opened.watch.Video.Description)
		mygo.RunOnMain(func() {
			if b.ownsNative(p, n) && ctx.Err() == nil {
				n.metadataCtx, n.metadataRoute, n.metadataWatch = ctx, route, opened.watch
				n.description = description
				p.win.Invalidate()
				b.fetchNativeTags(p, n)
				b.fetchVisibleNativeComments(p, n)
			}
		})
	}()
}

func (b *browser) startNativeDecoder(p *playerWindow, n *nativePlayer, ticket uint64, opened nativeOpening, err error) bool {
	if !b.ownsNative(p, n) {
		return false
	}
	n.loadingStream, n.relay = false, opened.relay
	n.videoID = opened.watch.Video.ID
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
		p.win.Invalidate()
		return false
	}
	stream, err := video.OpenURL(opened.local)
	if !b.ownsNative(p, n) {
		if stream != nil {
			stream.Close()
		}
		return false
	}
	if err != nil {
		n.failStream("Windows の動画再生機能で配信を開けませんでした。")
		p.win.Invalidate()
		return false
	}
	b.prepareNativeDecoder(n, stream)
	p.title = opened.title
	p.win.SetTitle(opened.title + " ・ " + appName)
	p.win.Invalidate()
	return true
}

// Restore audio and the requested pause before the first picture can play.
// A held first picture owns the startup seek until presentation completes.
func (b *browser) prepareNativeDecoder(n *nativePlayer, stream *ui.VideoPlayer) {
	n.stream = stream
	b.applyNativeAudio(stream)
	if restore := n.qualityRestore; restore != nil {
		stream.SetVolume(restore.volume)
		stream.SetMuted(restore.muted)
	}
	n.startTarget = n.startAt
	n.startMetricsAllowed = stream.PrepareStartWithHold(n.startAt, n.holdStartPicture)
	if n.startMetricsAllowed {
		n.startAt = 0
	}
	if n.pauseRequested {
		stream.Pause()
	}
	n.status = ""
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
	n.releaseStream()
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

// Read Media Foundation status only for the current decoder, after UI
// commands have been applied and before submitting another picture.
func (n *nativePlayer) checkDecoder(c *ui.Context) {
	s := n.stream
	if s == nil {
		return
	}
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
}

// One sample feeds video presentation, comment follow and the seek controls.
// Only a confirmed position can replace the retry and handoff position.
type nativeFrame struct {
	stream            *ui.VideoPlayer
	current, duration time.Duration
}

func (b *browser) sampleNativeFrame(p *playerWindow, n *nativePlayer) nativeFrame {
	s := n.stream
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
	return nativeFrame{s, current, duration}
}
