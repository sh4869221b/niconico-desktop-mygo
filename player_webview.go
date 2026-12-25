package main

import (
	"time"

	"github.com/sh4869221b/niconico-desktop-mygo/internal/nicourl"
	"github.com/sh4869221b/niconico-mygo-shared/mygo"
)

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
	p.win.Invalidate()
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
	b.bindPlayerPage(p, view)
}

func (b *browser) ownsPlayerPage(p *playerWindow, view *mygo.WebView) bool {
	return view != nil && b.ownsWebPlayer(p) && p.view == view && !p.replaceFailedWebView
}

func (b *browser) bindPlayerPage(p *playerWindow, view *mygo.WebView) {
	active := func() bool { return b.ownsPlayerPage(p, view) }
	page := view.Page()
	page.OnWillNavigate(func(e *mygo.NavigateEvent) {
		if !active() {
			e.PreventDefault()
			return
		}
		b.handlePlayerWebNavigation(p, e)
	})
	page.SetWindowOpenHandler(func(req mygo.WindowOpenRequest) *mygo.WindowOptions {
		u := nicourl.ParsePopup(req.URL, req.UserInitiated)
		if !active() || u == nil {
			return nil
		}
		target := u.String()
		dest := routeFor(target)
		if b.routeOfficialSignIn(target) || b.handoffWatch(p, dest) || req.UserInitiated && b.browseFromPlayer(p, dest, false) {
			return nil
		}
		go mygo.RunOnMain(func() {
			if active() {
				p.load(target, req.UserInitiated && dest.kind == screenVideo && dest.link == p.webVideo)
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
			p.win.Invalidate()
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
		p.win.Invalidate()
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
