package main

import (
	"time"

	"github.com/sh4869221b/niconico-desktop-mygo/internal/nicourl"
	"github.com/sh4869221b/niconico-mygo-shared/mygo"
)

func (b *browser) officialWebViewOptions(preload string) mygo.WebViewOptions {
	return mygo.WebViewOptions{Page: mygo.PageOptions{
		Untrusted: true, DevTools: mygo.DevToolsDisabled, Session: b.session,
		PreloadScript: preload, ZoomControl: true,
	}}
}

func (b *browser) ownsOfficial(view *mygo.WebView) bool {
	return view != nil && !b.closed && b.official && b.web == view
}

func (b *browser) attachOfficial() {
	b.attachOfficialUsing(b.win.NewWebView)
}

func (b *browser) attachOfficialUsing(create func(mygo.WebViewOptions) (*mygo.WebView, error)) {
	if b.closed || !b.official || b.web != nil || b.openingOfficial {
		return
	}
	b.openingOfficial = true
	defer func() { b.openingOfficial = false }()
	if b.session != nil {
		b.commentLanguageWarning = setJapaneseComments(b.session.Cookies.Set, time.Now()) != nil
	}
	if b.closed || !b.official {
		return
	}
	// Creating a controller may dispatch close or navigation events.
	view, err := create(b.officialWebViewOptions(""))
	if err != nil || b.closed || !b.official {
		if view != nil {
			view.Destroy()
		}
		if !b.closed && b.official {
			b.officialLoading = false
			b.reportStatus("WebView2を起動できません。Microsoft Edge WebView2 Runtimeを確認してください。")
		}
		return
	}
	b.web = view
	b.bindOfficialPage(view)
}

func (b *browser) bindOfficialPage(view *mygo.WebView) {
	p := view.Page()
	active := func() bool { return b.ownsOfficial(view) }
	p.OnWillNavigate(func(e *mygo.NavigateEvent) {
		if !active() {
			e.PreventDefault()
			return
		}
		if nicourl.ParseNavigation(e.URL) == nil {
			e.PreventDefault()
			message := "ニコニコ以外への移動をブロックしました。"
			if b.officialTarget == login {
				message += "外部事業者のログインは利用できません。"
				b.loginHelp = true
			}
			b.reportStatus(message)
		} else if b.routeOfficialSignIn(e.URL) || b.playOfficialLink(view, e.URL, false) {
			e.PreventDefault()
		} else {
			b.trackOfficialLogin(&b.officialLogin, e.URL)
			b.loading()
		}
		b.win.Invalidate()
	})
	p.SetWindowOpenHandler(func(req mygo.WindowOpenRequest) *mygo.WindowOptions {
		if !active() {
			return nil
		}
		if u := nicourl.ParsePopup(req.URL, req.UserInitiated); u != nil {
			target := u.String()
			if b.routeOfficialSignIn(target) || b.playOfficialLink(view, target, false) {
				return nil
			}
			// Do not re-enter the WebView2 callback to navigate.
			go mygo.RunOnMain(func() {
				if active() {
					b.beginOfficialLoading()
					b.loadOfficial(target)
				}
			})
		} else {
			message := "アプリ外の新規ウィンドウは開きません。"
			if b.officialTarget == login {
				message += "ニコニコのログイン方法を選んでください。"
				b.loginHelp = true
			}
			b.reportStatus(message)
		}
		return nil
	})
	p.OnDidNavigate(func(raw string) {
		if !active() {
			return
		}
		b.trackOfficialLogin(&b.officialLogin, raw)
		b.loading()
		b.playOfficialLink(view, raw, true)
		b.win.Invalidate()
	})
	p.OnPageTitleUpdated(func(e *mygo.TitleEvent) {
		e.PreventDefault()
		if !active() {
			return
		}
		b.title, b.officialTitleSource = e.Title, p.URL()
		if !p.IsLoading() {
			b.updateOfficialPinTitle()
		}
		b.win.Invalidate()
	})
	p.OnDidFinishLoad(func() {
		if !active() {
			return
		}
		raw := p.URL()
		if b.playOfficialLink(view, raw, true) {
			return
		}
		b.finishOfficialLogin(&b.officialLogin, raw)
		b.finishOfficialPage(raw)
		b.showSearchRoute(routeFor(raw))
		if b.loaded {
			b.reportStatus("ニコニコ公式ページ")
		} else {
			b.reportStatus("対応するページを開いてください。")
		}
		b.win.Invalidate()
	})
	p.OnDidFailLoad(func(_ *mygo.LoadError) {
		b.failOfficialLoad(view, "ページを読み込めませんでした。接続を確認してください。")
	})
	p.OnRenderProcessGone(func(_ string) {
		b.failOfficialLoad(view, "表示が終了しました。「更新」で再読み込みできます。")
	})
	b.loadOfficial(b.officialTarget)
	// pushState and hash changes do not always emit a new-document event.
	watchWebSource(active, func() {
		raw := p.URL()
		if !b.playOfficialLink(view, raw, true) && b.loaded && raw != b.source {
			b.source = raw
			b.showSearchRoute(routeFor(raw))
			b.win.Invalidate()
		}
	})
}

func (b *browser) failOfficialLoad(view *mygo.WebView, message string) {
	if !b.ownsOfficial(view) {
		return
	}
	b.loaded, b.officialLoading = false, false
	b.reportStatus(message)
}

func (b *browser) beginOfficialLoading() {
	b.officialLoading = false
	b.loading()
}

func (b *browser) loading() {
	b.loaded = false
	if !b.officialLoading {
		b.officialLoading = true
		b.reportStatus("読み込み中…")
	}
	b.title, b.officialTitleSource = "", ""
}

func (b *browser) loadOfficial(target string) {
	view := b.web
	if !b.ownsOfficial(view) || nicourl.ParseNavigation(target) == nil {
		return
	}
	b.trackOfficialLogin(&b.officialLogin, target)
	b.loading()
	if err := view.Page().LoadURL(target); err != nil {
		b.failOfficialLoad(view, "ページを開けませんでした。")
	} else if b.ownsOfficial(view) {
		b.win.Invalidate()
	}
}

func (b *browser) updateOfficialPinTitle() {
	if b.loaded && b.officialTitleSource == b.source {
		b.updatePinTitle(b.source, b.title)
	}
}

func (b *browser) finishOfficialPage(raw string) {
	b.source, b.loaded = raw, nicourl.ParseNavigation(raw) != nil
	b.officialLoading = false
	b.updateOfficialPinTitle()
}

// Both official pages and the web player can change URLs without a
// new-document event. Stop polling as soon as the original view detaches.
const webSourceInterval = 500 * time.Millisecond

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
