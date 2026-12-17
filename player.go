package main

import (
	"context"
	"net/url"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sh4869221b/niconico-desktop-mygo/internal/nicourl"
)

const webSourceInterval = 500 * time.Millisecond
const webTitleDOMInterval = 2 * time.Second
const maxTitleLookups = 3

type playerWindow struct {
	webViewSignal   *ui.Signal[*mygo.WebView]
	webStatusSignal *ui.Signal[webPlayerStatus]

	nativeView             *ui.Signal[nativeViewState]
	themeCache             appThemeCache
	win                    *mygo.Window
	view                   *mygo.WebView
	mode                   playbackMode
	native                 *nativePlayer
	target, title, status  string
	commentLanguageWarning bool
	attachingWeb           bool
	failedWebTarget        string
	replaceFailedWebView   bool
	historySuppressed      map[string]bool
	lastHistoryWrite       time.Time
	lastHistoryCompleted   bool
	saveForNavigation      func() bool
	historyVisitURL        string
	historyVisitAt         time.Time
	queuedHistoryVisit     *time.Time // Once submitted, the storage worker owns the time.
	historyTarget          string     // saved watch URL before applying a generated resume position
	previousViewVisit      uint64
	previousViewKey        string
	previousViewAt         time.Time
	shareNotice            *ui.Signal[string]
	nativeShareTarget      string
	nativeShareBase        string
	progressSaveNotice     string
	webHistoryPending      bool
	webVideo               string // the video currently allowed in this WebView
	returningToVideo       bool
	playedWatch            screenRoute
	playedVideo            string // canonical ID verified by the watch page and its media session
	playedPosition         *webPlaybackPosition
	restoring              *webPlaybackRestore
	restoreToken           uint64
	document               playerDocument
	officialLogin          officialLoginVisit
}

func (p *playerWindow) resumeHistory(video string) {
	delete(p.historySuppressed, video)
	p.historyVisitURL = ""
	p.historyVisitAt, p.lastHistoryWrite = time.Time{}, time.Time{}
	p.queuedHistoryVisit = nil
	p.webHistoryPending = false
	p.previousViewKey, p.previousViewAt = "", time.Time{}
}

func (p *playerWindow) visitWebVideo(video string) {
	if p.webVideo != video {
		p.resumeHistory(video)
		p.webVideo = video
	}
}

func (p *playerWindow) needsNativePlayer(route screenRoute, mode playbackMode) bool {
	return mode == nativePlayback && route.kind == screenVideo && route.link != p.webVideo
}

type playerDocument struct {
	loading              bool
	loaded               bool
	revision             uint64
	committedURL         string
	source, video, title string
	titleAttempts        int
	titleRetryAt         time.Time
	nextTitleDOM         time.Time
	cancelTitleLookup    context.CancelFunc
}

func (d *playerDocument) begin() {
	d.loading = true
	d.committedURL = ""
	d.resetTitleLookup()
}

func (d *playerDocument) commit(raw string) {
	if !d.loading {
		d.begin()
	}
	d.committedURL = raw
	d.loaded = false
	d.title = ""
}

func (d *playerDocument) finish(raw string) {
	d.loading, d.loaded, d.source = false, nicourl.ParseNavigation(raw) != nil, ""
	d.committedURL = ""
}

func (d *playerDocument) stopLoad() {
	// A failure before commit can leave the previously loaded page in place.
	d.loading = false
	d.committedURL = ""
}

func (d *playerDocument) resetTitleLookup() {
	d.stopTitleLookup()
	d.revision++
	d.titleAttempts, d.titleRetryAt = 0, time.Time{}
	d.nextTitleDOM = time.Time{}
}

func (d *playerDocument) stopTitleLookup() {
	if d.cancelTitleLookup != nil {
		d.cancelTitleLookup()
		d.cancelTitleLookup = nil
	}
}

func (d *playerDocument) startTitleLookup(now time.Time) (context.Context, bool) {
	if !d.loaded || d.loading || d.video == "" || d.title != "" || d.cancelTitleLookup != nil ||
		d.titleAttempts >= maxTitleLookups || now.Before(d.titleRetryAt) {
		return nil, false
	}
	ctx, cancel := context.WithCancel(context.Background())
	d.cancelTitleLookup = cancel
	d.titleAttempts++
	return ctx, true
}

func (d *playerDocument) finishTitleLookup(revision uint64, video string, now time.Time) bool {
	if d.revision != revision || d.video != video || d.cancelTitleLookup == nil {
		return false
	}
	d.stopTitleLookup()
	d.titleRetryAt = now.Add(time.Duration(d.titleAttempts) * time.Second)
	return true
}

func (d *playerDocument) observe(raw string, route screenRoute) bool {
	changed := d.source != raw
	d.source = raw
	video := ""
	if route.kind == screenVideo {
		video = route.link
	}
	if d.video != video {
		d.video, d.title = video, ""
		d.resetTitleLookup()
	}
	return changed
}

func (d *playerDocument) acceptTitle(revision uint64, video, title string) bool {
	if title = strings.TrimSpace(title); !d.loaded || d.loading || d.revision != revision || video == "" || d.video != video || title == "" || d.title != "" {
		return false
	}
	d.title = title
	d.stopTitleLookup()
	return true
}

func (b *browser) openPlayer(raw string) { b.openPlayerMode(raw, b.playMode) }

type playbackPage interface {
	IsLoading() bool
	URL() string
}

type playbackTitlePage interface {
	playbackPage
	EvalContext(context.Context, string) (any, error)
}

// A bare watch link is a request to bring the existing video forward. Even
// from=0 is an explicit seek request and must take the normal loading path.
func (p *playerWindow) canFocusPlayback(route screenRoute, mode playbackMode, page playbackPage) bool {
	if p.mode != mode || route.kind != screenVideo {
		return false
	}
	u, _ := url.Parse(route.target)
	if u.Query().Has("from") {
		return false
	}
	if mode == nativePlayback {
		return p.native != nil && (p.native.loadingStream || p.native.stream != nil) && routeFor(p.target).link == route.link
	}
	return page != nil && p.failedWebTarget == "" && !p.replaceFailedWebView && p.document.loaded && !p.document.loading &&
		!page.IsLoading() && routeFor(page.URL()).link == route.link
}

func (b *browser) openPlayerMode(raw string, mode playbackMode) {
	b.openPlayerWithHistoryTarget(raw, mode, "")
}

func (b *browser) openPlayerWithHistoryTarget(raw string, mode playbackMode, historyTarget string) {
	if mode != nativePlayback {
		mode = webPlayback
	}
	route := routeFor(raw)
	if route.kind != screenVideo {
		return
	}
	b.playbackRequest++
	request := b.playbackRequest
	// UI callbacks run while the frame is being built; create and navigate
	// the native window after that callback finishes.
	go mygo.RunOnMain(func() {
		b.openPlayerAfterProgress(request, route, mode, func() {
			b.showPlayer(raw, route, mode, historyTarget)
		})
	})
}

func (b *browser) openPlayerAfterProgress(request uint64, route screenRoute, mode playbackMode, open func()) {
	canContinue := func() bool {
		return !b.closed && b.playbackRequest == request && !b.libraryClosePreparing &&
			!b.libraryCloseReady && !b.librarySessionEnding &&
			(b.librarySaves == nil || b.librarySaves.closeBy.IsZero())
	}
	if !canContinue() {
		return
	}
	if p := b.player; p != nil {
		var page playbackPage
		if mode == webPlayback && p.view != nil {
			page = p.view.Page()
		}
		if p.canFocusPlayback(route, mode, page) {
			p.win.Show()
			p.win.Focus()
			return
		}
		accepted := b.flushPlayerProgress(p)
		// Capturing a WebView sample can dispatch other window events.
		if !canContinue() || b.player != p {
			return
		}
		if !b.reportPlaybackProgressAcceptance(p, accepted) {
			return
		}
	}
	open()
}

func (b *browser) reportPlaybackProgressAcceptance(p *playerWindow, accepted bool) bool {
	if !accepted {
		p.progressSaveNotice = "再生位置の保存待ちが上限に達しました。保存後に切り替えを再試行してください。"
		b.reportStatus(p.progressSaveNotice)
		if p.win != nil {
			// TODO(mygo 1.0): w.Invalidate() only repaints in 1.0, and runs no view again: keep what the view shows in signals, and set them (from a goroutine, in c.Post or w.Update)
			p.invalidateWebPlayer()
		}
		return false
	}
	if p.progressSaveNotice != "" && p.progressSaveNotice == b.status {
		b.reportStatus("")
	}
	p.progressSaveNotice = ""
	return true
}

func (b *browser) showPlayer(raw string, route screenRoute, mode playbackMode, historyTarget string) {
	var restore *webPlaybackRestore
	var previousView time.Time
	preservePreviousView := false
	if p := b.player; p != nil && p.mode == nativePlayback && mode == webPlayback {
		restore = p.nativeWebRestore(route, time.Now())
	}
	if p := b.player; p != nil && p.mode != mode {
		if p.previousViewKey == route.link {
			previousView, preservePreviousView = p.previousViewAt, true
		}
		if historyTarget == "" && raw == p.target {
			historyTarget = p.historyTarget
		}
		b.leavePlayerLogin(p)
		b.player = nil
		p.win.Close()
	}
	if p := b.player; p != nil {
		p.resumeHistory(route.link)
		p.historyTarget = historyTarget
		if p.mode == nativePlayback {
			b.rememberPlayerPreviousView(p, route.link)
			b.loadNativePlayer(p, route)
			p.win.Show()
			p.win.Focus()
			return
		}
		p.visitWebVideo(route.link)
		b.rememberPlayerPreviousView(p, route.link)
		p.restoring = nil
		p.target = route.target
		b.startWebPlayer(p)
		p.win.Show()
		p.win.Focus()
		return
	}
	p := &playerWindow{mode: mode, target: route.target, historyTarget: historyTarget, webVideo: route.link, status: "再生を準備しています…"}
	if preservePreviousView {
		p.previousViewKey, p.previousViewAt = route.link, previousView
	} else {
		b.rememberPlayerPreviousView(p, route.link)
	}
	if restore != nil {
		p.restoring, p.restoreToken, p.target = restore, restore.token, restore.target
	}
	p.win = mygo.NewWindow(mygo.WindowOptions{
		StateKey: "player", Title: appName + " · プレーヤー",
		Width: 1060, Height: 700, MinWidth: 560, MinHeight: 420,
		Content: ui.View(func() { b.drawPlayer(p) }),
		Page:    mygo.PageOptions{DevTools: mygo.DevToolsDisabled},
	})
	_ = p.win.SetIcon(appIconPNG)
	b.player = p
	p.saveForNavigation = func() bool { return b.queueWebNavigationProgress(p) }
	p.win.OnClose(func(event *mygo.CloseEvent) {
		if !b.closed && !b.libraryCloseReady && !b.librarySessionEnding && !b.flushPlayerProgress(p) {
			event.PreventDefault()
		}
	})
	p.win.OnBlur(p.cancelNativeScrub)
	p.win.OnClosed(func() {
		// MyGo destroys WebViews owned by a closed window.
		if b.player == p {
			b.leavePlayerLogin(p)
			b.player = nil
		}
		p.view = nil
		p.document.resetTitleLookup()
		p.stopNative()
	})
	if mode == nativePlayback {
		b.loadNativePlayer(p, route)
	} else {
		b.attachPlayer(p)
	}
}

func (b *browser) ownsWebPlayer(p *playerWindow) bool {
	return b.player == p && !b.closed && p.mode == webPlayback
}

func (b *browser) leavePlayerLogin(p *playerWindow) {
	if b.ownsWebPlayer(p) && b.leaveOfficialLogin(&p.officialLogin) {
		b.checkLogin()
	}
}

func (b *browser) startWebPlayer(p *playerWindow) {
	if p.attachingWeb {
		return
	}
	if p.replaceFailedWebView {
		b.leavePlayerLogin(p)
		p.discardWebView()
	}
	if p.view == nil {
		b.attachPlayer(p)
		return
	}
	p.load(p.target, false)
}

func (p *playerWindow) discardWebView() {
	view := p.view
	p.view, p.restoring, p.returningToVideo = nil, nil, false
	p.invalidateWebPlayer()
	p.replaceFailedWebView = false
	p.document.resetTitleLookup()
	p.document = playerDocument{revision: p.document.revision}
	p.playedWatch, p.playedVideo, p.playedPosition = screenRoute{}, "", nil
	if view != nil {
		view.Destroy()
	}
}

func (p *playerWindow) failWebPlayer(raw, message string, replaceView bool) {
	if routeFor(raw).kind != screenVideo {
		raw = p.target
	}
	p.failedWebTarget, p.replaceFailedWebView, p.status = raw, replaceView, message
	// TODO(mygo 1.0): w.Invalidate() only repaints in 1.0, and runs no view again: keep what the view shows in signals, and set them (from a goroutine, in c.Post or w.Update)
	p.invalidateWebPlayer()
}

func (b *browser) recoverPlayer(p *playerWindow, mode playbackMode) {
	// Platform WebView calls can enter the UI loop. Queue them outside draw.
	go mygo.RunOnMain(func() {
		if !b.ownsWebPlayer(p) || p.attachingWeb || p.failedWebTarget == "" {
			return
		}
		route := routeFor(p.failedWebTarget)
		if route.kind != screenVideo {
			return
		}
		p.target = route.target
		p.visitWebVideo(route.link)
		b.rememberPlayerPreviousView(p, route.link)
		if mode == nativePlayback {
			p.failedWebTarget = ""
			b.leavePlayerLogin(p)
			p.discardWebView()
			p.mode = nativePlayback
			b.loadNativePlayer(p, route)
		} else {
			b.startWebPlayer(p)
		}
	})
}

func (b *browser) attachPlayer(p *playerWindow) {
	b.attachPlayerUsing(p, p.win.NewWebView)
}

func (b *browser) attachPlayerUsing(p *playerWindow, create func(mygo.WebViewOptions) (*mygo.WebView, error)) {
	if !b.ownsWebPlayer(p) || p.attachingWeb || p.view != nil {
		return
	}
	p.attachingWeb = true
	defer func() { p.attachingWeb = false }()
	p.failedWebTarget, p.status = "", "再生を準備しています…"
	// TODO(mygo 1.0): w.Invalidate() only repaints in 1.0, and runs no view again: keep what the view shows in signals, and set them (from a goroutine, in c.Post or w.Update)
	p.invalidateWebPlayer()
	if b.session != nil {
		p.commentLanguageWarning = setJapaneseComments(b.session.Cookies.Set, time.Now()) != nil
	}
	if !b.ownsWebPlayer(p) {
		return
	}
	view, err := create(b.officialWebViewOptions(webPlayerPreload))
	if !b.ownsWebPlayer(p) || err != nil {
		if view != nil {
			view.Destroy()
		}
		if b.ownsWebPlayer(p) {
			p.failWebPlayer(p.target, "公式プレーヤーを起動できません。WebView2 Runtimeを確認してください。", false)
		}
		return
	}
	p.view = view
	p.invalidateWebPlayer()
	active := func() bool { return b.ownsWebPlayer(p) && p.view == view && !p.replaceFailedWebView }
	page := view.Page()
	page.OnWillNavigate(func(e *mygo.NavigateEvent) {
		if !active() {
			e.PreventDefault()
			return
		}
		b.handlePlayerWebNavigation(p, e)
	})
	page.SetWindowOpenHandler(func(req mygo.WindowOpenRequest) *mygo.WindowOptions {
		u := nicourl.ParseNavigation(req.URL)
		if !active() || u == nil || !req.UserInitiated && !strings.EqualFold(u.Hostname(), "account.nicovideo.jp") {
			return nil
		}
		dest := routeFor(u.String())
		if b.routeOfficialSignIn(u.String()) || b.handoffWatch(p, dest) || req.UserInitiated && b.browseFromPlayer(p, dest, false) {
			return nil
		}
		go mygo.RunOnMain(func() {
			if active() {
				p.load(u.String(), req.UserInitiated && dest.kind == screenVideo && dest.link == p.webVideo)
			}
		})
		return nil
	})
	page.OnPageTitleUpdated(func(e *mygo.TitleEvent) {
		e.PreventDefault()
	})
	page.OnDidStartLoad(func(raw string) {
		if active() {
			if p.restoring != nil && routeFor(raw).target != p.restoring.target {
				p.restoring = nil
			}
			p.document.begin()
			p.failedWebTarget, p.status = "", ""
			p.invalidateWebPlayer()
		}
	})
	page.OnDidNavigate(func(raw string) {
		if !active() {
			return
		}
		p.document.commit(raw)
		b.trackOfficialLogin(&p.officialLogin, raw)
		dest := routeFor(raw)
		if !b.handoffWatch(p, dest) && !b.browseFromPlayer(p, dest, true) {
			p.setWebTitle()
		}
	})
	page.OnDidFinishLoad(func() {
		if !active() {
			return
		}
		raw := page.URL()
		b.finishOfficialLogin(&p.officialLogin, raw)
		p.finishWebLoad(raw)
		p.failedWebTarget, p.status = "", ""
		p.invalidateWebPlayer()
	})
	page.OnDidFailLoad(func(load *mygo.LoadError) {
		if !active() {
			return
		}
		p.document.stopLoad()
		p.restoring = nil
		p.failWebPlayer(load.URL, "動画ページを開けませんでした。", false)
	})
	page.OnDidCancelLoad(func() {
		if active() {
			p.document.stopLoad()
			p.restoring = nil
		}
	})
	page.OnRenderProcessGone(func(_ string) {
		if !active() {
			return
		}
		p.document.loaded = false
		p.document.stopLoad()
		p.restoring = nil
		p.document.resetTitleLookup()
		p.failWebPlayer(page.URL(), "公式プレーヤーの表示が終了しました。", true)
	})
	p.load(p.target, false)
	watchWebSource(active, func() { b.observePlayerPage(p, page, active) })
}

func (b *browser) handlePlayerWebNavigation(p *playerWindow, event *mygo.NavigateEvent) {
	dest := routeFor(event.URL)
	if nicourl.ParseNavigation(event.URL) == nil || b.routeOfficialSignIn(event.URL) || b.handoffWatch(p, dest) ||
		(event.UserInitiated || dest.isSearchPage()) && b.browseFromPlayer(p, dest, false) {
		event.PreventDefault()
		return
	}
	// An accepted navigation already saved the outgoing sample before its
	// start event. Redirects during that load do not need a second slot.
	if !p.document.loading && !b.queueWebNavigationProgress(p) {
		event.PreventDefault()
		return
	}
	b.trackOfficialLogin(&p.officialLogin, event.URL)
	if event.UserInitiated && dest.kind == screenVideo && dest.link == p.webVideo {
		p.resumeHistory(dest.link)
	}
}

func (b *browser) queueWebNavigationProgress(p *playerWindow) bool {
	// WebView may be deciding whether to navigate. Use its last verified
	// sample without evaluating the page again inside that callback.
	accepted := b.retryWebHistory(p) && b.savePlaybackProgress(p, time.Now(), true, true)
	return b.reportPlaybackProgressAcceptance(p, accepted)
}

func (r screenRoute) browsesInMain() bool {
	return r.officialBrowse || r.kind != screenVideo && r.kind != screenOfficial
}

func (r screenRoute) isSearchPage() bool {
	return r.kind == screenSearch || r.officialBrowse &&
		(strings.HasPrefix(r.link, home+"search/") || strings.HasPrefix(r.link, home+"tag/"))
}

func (b *browser) browseFromPlayer(p *playerWindow, dest screenRoute, alreadyNavigated bool) bool {
	if !dest.browsesInMain() {
		return false
	}
	if alreadyNavigated {
		if p.returningToVideo {
			return true
		}
		p.returningToVideo = true
	}
	revision := p.document.revision
	go mygo.RunOnMain(func() {
		if alreadyNavigated {
			defer func() { p.returningToVideo = false }()
		}
		if b.closed || b.player != p || p.view == nil {
			return
		}
		if alreadyNavigated {
			page := p.view.Page()
			if p.document.revision != revision || page.URL() != dest.target {
				return
			}
			// A history or same-document navigation may have already left the video.
			p.expireWebRestore(time.Now())
			p.captureWebPosition(page)
			if b.closed || b.player != p || p.view == nil || p.document.revision != revision || page.URL() != dest.target {
				return
			}
			p.returnToPlayedWatch()
		}
		b.finishOfficialLogin(&p.officialLogin, dest.target)
		b.navigate(dest.target)
		b.win.Show()
		b.win.Focus()
	})
	return true
}

func (b *browser) handoffWatch(p *playerWindow, route screenRoute) bool {
	if !p.needsNativePlayer(route, b.playMode) {
		return false
	}
	b.finishOfficialLogin(&p.officialLogin, route.target)
	b.openPlayer(route.target)
	return true
}

func watchWebSource(active func() bool, observe func()) {
	go func() {
		ticker := time.NewTicker(webSourceInterval)
		defer ticker.Stop()
		for range ticker.C {
			keep := false
			mygo.RunOnMain(func() {
				keep = active()
				if keep {
					observe()
				}
			})
			if !keep {
				return
			}
		}
	}()
}

func (b *browser) observePlayerPage(p *playerWindow, page *mygo.Page, active func() bool) {
	d := &p.document
	if p.expireWebRestore(time.Now()) {
		p.showWebRestoreFailure()
	}
	if d.loading || !d.loaded || page.IsLoading() {
		return
	}
	raw := page.URL()
	route := routeFor(raw)
	if b.handoffWatch(p, route) || b.browseFromPlayer(p, route, true) {
		return
	}
	if d.observe(raw, route) {
		if d.video != "" {
			p.visitWebVideo(d.video)
			b.rememberPlayerPreviousView(p, d.video)
			p.webHistoryPending = true
			// TODO(mygo 1.0): w.Invalidate() only repaints in 1.0, and runs no view again: keep what the view shows in signals, and set them (from a goroutine, in c.Post or w.Update)
			p.invalidateWebPlayer()
		}
		p.setWebTitle()
	}
	b.retryWebHistory(p)
	if route.kind == screenVideo {
		p.applyWebRestore(page, route)
		p.captureWebPosition(page)
		b.recordPlaybackProgress(p, time.Now(), false)
		if !active() || d.loading || page.URL() != raw {
			return
		}
	}
	b.observePlayerTitle(p, page, route, raw, active)
}

func (b *browser) observePlayerTitle(p *playerWindow, page playbackTitlePage, route screenRoute, raw string, active func() bool) {
	d := &p.document
	if !active() || d.video == "" || d.title != "" {
		return
	}

	revision, video := d.revision, d.video
	applyTitle := func(title string) {
		if active() && routeFor(page.URL()).link == video && !page.IsLoading() && d.acceptTitle(revision, video, title) {
			p.webHistoryPending = !b.recordVideo(p, video, d.title)
			if p.win != nil {
				p.setWebTitle()
			}
		}
	}
	now := time.Now()
	if !now.Before(d.nextTitleDOM) {
		// The watch response can stay on an old video or be missing
		// across many source checks. Keep trying, with a separate cadence.
		// Read ID and title together so a stale watch response cannot be
		// mistaken for the new page's metadata.
		d.nextTitleDOM = now.Add(webTitleDOMInterval)
		ctx, cancel := context.WithTimeout(context.Background(), webSourceInterval)
		value, err := page.EvalContext(ctx, `(() => {
			try {
				const data = JSON.parse(document.querySelector('meta[name="server-response"]').content);
				const video = data.data.response.$watchV4.data.video;
				return [location.href, video.id, video.title.slice(0, 1024)];
			} catch { return null; }
		})()`)
		cancel()
		if err == nil {
			applyTitle(watchResponseTitle(value, raw, route.key))
		}
	}
	if !active() || d.revision != revision || routeFor(page.URL()).link != video {
		return
	}
	// The server response in the DOM may still belong to the first document.
	// Look up metadata for this video ID without using the WebView's cookies.
	lookupCtx, ok := d.startTitleLookup(time.Now())
	if !ok {
		return
	}
	go func() {
		result, err := b.catalog.video(lookupCtx, route)
		b.onCatalogMain(func() {
			if active() && d.finishTitleLookup(revision, video, time.Now()) && err == nil {
				applyTitle(result.title)
			}
		})
	}()
}

func (b *browser) retryWebHistory(p *playerWindow) bool {
	if p.webHistoryPending {
		p.webHistoryPending = !b.recordVideo(p, p.document.video, p.document.title)
	}
	return !p.webHistoryPending
}

func watchResponseTitle(value any, raw, videoID string) string {
	if pair, ok := value.([]any); ok && len(pair) == 3 && pair[0] == raw && pair[1] == videoID {
		title, _ := pair[2].(string)
		return title
	}
	return ""
}

func (p *playerWindow) setWebTitle() {
	windowTitle := appName + " · プレーヤー"
	if p.document.title != "" {
		windowTitle = p.document.title + " · " + appName
	}
	p.win.SetTitle(windowTitle)
}

func (p *playerWindow) canNavigateWeb() bool {
	return p.saveForNavigation == nil || p.saveForNavigation()
}

func (p *playerWindow) load(target string, restartVisit bool) {
	if p.view == nil || nicourl.ParseNavigation(target) == nil || !p.canNavigateWeb() {
		return
	}
	if restartVisit {
		p.resumeHistory(routeFor(target).link)
	}
	p.failedWebTarget, p.status = "", ""
	if err := p.view.Page().LoadURL(target); err != nil {
		p.restoring = nil
		p.failWebPlayer(target, "動画ページを開けませんでした。", false)
	}
	// TODO(mygo 1.0): w.Invalidate() only repaints in 1.0, and runs no view again: keep what the view shows in signals, and set them (from a goroutine, in c.Post or w.Update)
	p.invalidateWebPlayer()
}

type webPlayerStatus struct {
	message, progress, failedTarget string
	languageWarning                 bool
	previous                        time.Time
}

func (p *playerWindow) invalidateWebPlayer() {
	if p.webViewSignal == nil {
		p.webViewSignal = ui.NewSignal((*mygo.WebView)(nil))
		p.webStatusSignal = ui.NewSignal(webPlayerStatus{})
	}
	view := p.view
	if p.replaceFailedWebView {
		view = nil
	}
	p.webViewSignal.Set(view)
	p.webStatusSignal.Set(webPlayerStatus{p.status, p.progressSaveNotice, p.failedWebTarget, p.commentLanguageWarning, p.previousViewAt})
	if p.win != nil {
		p.win.Invalidate()
	}
}

func (p *playerWindow) draw(recover func(playbackMode)) {
	p.invalidateWebPlayer()
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Surface)).Children(func() {
		ui.DynamicOn(p.webViewSignal.Get, func(view *mygo.WebView) {
			if view != nil {
				ui.WebView(view).Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0))
			}
		})
		ui.DynamicOn(p.webStatusSignal.Get, func(state webPlayerStatus) {
			if state.message != "" {
				ui.Text(state.message).Role(ui.RoleStatus)
			}
			if state.progress != "" {
				ui.Text(state.progress).Role(ui.RoleStatus)
			}
			if state.failedTarget != "" {
				ui.Row().Style(s.Gap(8), s.Padding(6, 12), s.Wrap(true)).Children(func() {
					ui.PrimaryButton("公式プレーヤーを再試行").OnClick(func() { recover(webPlayback) })
					ui.Button("この動画を独自プレーヤーで開く").OnClick(func() { recover(nativePlayback) })
				})
			}
			if !state.previous.IsZero() {
				ui.Row().Style(s.Width(s.Fill), s.Padding(4, 12)).Children(func() { drawPreviousView(state.previous) })
			}
			if state.languageWarning {
				ui.Text(commentLanguageWarning).Style(s.TextColor(s.Palette.TextMuted), s.Padding(5, 12))
			}
		})
		ui.DynamicOn(p.webViewSignal.Get, func(view *mygo.WebView) {
			var page playbackPage
			if view != nil {
				page = view.Page()
			}
			p.drawSharing(page)
		})
	})
}
