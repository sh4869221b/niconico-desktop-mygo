package main

import (
	"strings"

	"github.com/sh4869221b/niconico-desktop-mygo/internal/nicourl"
	"github.com/sh4869221b/niconico-mygo-shared/mygo"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

const loginWindowTitle = appName + " · ニコニコ公式ログイン"

type loginWindow struct {
	win       *mygo.Window
	view      *mygo.WebView
	visit     officialLoginVisit
	status    string
	failed    bool
	confirmed bool
}

// This window accepts only the existing first-party account and video
// destinations. A successful account return still needs a session check.
func officialLoginWindowURL(raw string) bool {
	u := nicourl.ParseNavigation(raw)
	return u != nil && (strings.EqualFold(u.Hostname(), "account.nicovideo.jp") || nicourl.IsVideoHost(u.Hostname()))
}

func loginWindowPageStatus(raw string) string {
	account, _, _ := officialLoginPage(raw)
	if account {
		return "ニコニコ公式ページ（account.nicovideo.jp）"
	}
	return "ニコニコ公式ページから戻りました。"
}

// Route first-party sign-in links from either embedded view to the
// same login window without navigating the current document.
func (b *browser) routeOfficialSignIn(raw string) bool {
	_, action, _ := officialLoginPage(raw)
	if action != officialSignIn {
		return false
	}
	if b.win != nil {
		go mygo.RunOnMain(b.requestLoginWindow)
	}
	return true
}

func (b *browser) requestLoginWindow() {
	if b.closed || b.win == nil || b.session == nil {
		return
	}
	if current := b.loginWindow; current != nil {
		current.win.Show()
		current.win.Focus()
		return
	}
	if b.loginWindowPending {
		return
	}
	// The explicit click is the point to recheck the shared session.
	// A status left over from startup may already have expired.
	b.loginWindowPending = true
	b.checkLoginAfter(func(state loginState, current bool) {
		b.loginWindowPending = false
		if !current {
			return
		}
		if state == loginAuthenticated {
			b.reportStatus("すでにニコニコにログインしています。")
			return
		}
		b.openLoginWindow()
	})
}

func (b *browser) openLoginWindow() {
	if b.closed || b.loginWindow != nil {
		return
	}
	w := &loginWindow{status: "ニコニコ公式ログインを読み込んでいます…"}
	b.loginWindow = w
	w.win = mygo.NewWindow(mygo.WindowOptions{
		Parent: b.win, Title: loginWindowTitle, Width: 740, Height: 700, MinWidth: 420, MinHeight: 400,
		Content: ui.View(func(c *ui.Context) { b.drawLoginWindow(c, w) }),
	})
	_ = w.win.SetIcon(appIconPNG)
	w.win.OnClosed(func() { b.closeLoginWindow(w) })
	b.loadLoginWindow(w)
}

func (b *browser) closeLoginWindow(w *loginWindow) {
	if b.loginWindow != w {
		return
	}
	b.loginWindow = nil
	if b.closed || w.confirmed {
		return
	}
	// The shared profile may already have switched accounts before a
	// navigation or verification completed.
	b.returnFromOfficialLogin(true)
	b.checkLogin()
}

func (b *browser) loadLoginWindow(w *loginWindow) {
	if b.closed || b.loginWindow != w {
		return
	}
	w.status, w.failed = "ニコニコ公式ログインを読み込んでいます…", false
	b.trackOfficialLogin(&w.visit, login)
	if w.view == nil {
		view, err := w.win.NewWebView(b.officialWebViewOptions(""))
		if b.closed || b.loginWindow != w {
			if view != nil {
				view.Destroy()
			}
			return
		}
		if err != nil {
			w.fail("公式ログインを表示できません。Microsoft Edge WebView2 Runtimeを確認してください。")
			return
		}
		w.view = view
		p := view.Page()
		active := func() bool { return !b.closed && b.loginWindow == w && w.view == view }
		p.OnWillNavigate(func(e *mygo.NavigateEvent) {
			if !active() || !officialLoginWindowURL(e.URL) {
				e.PreventDefault()
				if active() {
					w.fail("ニコニコ以外への移動をブロックしました。ニコニコのアカウントで試してください。")
				}
			}
		})
		p.SetWindowOpenHandler(func(mygo.WindowOpenRequest) *mygo.WindowOptions {
			if active() {
				w.fail("別のWebページを開けません。ニコニコのアカウントで試してください。")
			}
			return nil
		})
		p.OnPageTitleUpdated(func(e *mygo.TitleEvent) { e.PreventDefault() })
		p.OnDidFinishLoad(func() {
			if !active() || !officialLoginWindowURL(p.URL()) {
				return
			}
			w.status, w.failed = loginWindowPageStatus(p.URL()), false
			w.win.Invalidate()
			if w.visit.finish(p.URL()) {
				b.verifyLoginWindow(w)
			}
		})
		p.OnDidFailLoad(func(err *mygo.LoadError) {
			if active() {
				w.fail("公式ログインページを読み込めませんでした。接続を確認して再試行してください。")
			}
		})
		p.OnRenderProcessGone(func(string) {
			if active() {
				w.view = nil
				w.fail("公式ログイン画面が終了しました。再試行してください。")
				go mygo.RunOnMain(view.Destroy)
			}
		})
	}
	if err := w.view.Page().LoadURL(login); err != nil {
		w.fail("公式ログインページを開けませんでした。再試行してください。")
	}
	w.win.Invalidate()
}

func (w *loginWindow) fail(message string) {
	w.status, w.failed = message, true
	w.win.Invalidate()
}

func (b *browser) verifyLoginWindow(w *loginWindow) {
	if b.closed || b.loginWindow != w {
		return
	}
	w.status = "ログイン状態を確認しています…"
	w.win.Invalidate()
	b.checkLoginWindowSession(w, func(state loginState) {
		if state == loginAuthenticated {
			b.reportStatus("ニコニコにログインしました。")
			w.win.Close()
			return
		}
		w.fail("ログインを確認できませんでした。公式ページで操作を続けるか、再試行してください。")
	})
}

func (b *browser) checkLoginWindowSession(w *loginWindow, complete func(loginState)) {
	b.checkLoginAfter(func(state loginState, current bool) {
		if !current || b.loginWindow != w {
			return
		}
		if state == loginAuthenticated {
			b.returnFromOfficialLogin(true)
			if b.ownListOpen() {
				// Refresh the visible route even if the user returned to it
				// from cached history while the session check was running.
				b.refreshNative()
			}
			w.confirmed = true
		}
		complete(state)
	})
}

func (b *browser) drawLoginWindow(c *ui.Context, w *loginWindow) {
	ui.Column(c).Fill().Background(c.Theme().Surface).Children(func() {
		ui.Row(c).FillWidth().Padding(8, 12).Gap(8).Wrap().Children(func() {
			ui.Text(c, "ニコニコ公式ログイン").Bold()
			if ui.Button(c, "閉じる").Clicked() {
				go mygo.RunOnMain(w.win.Close)
			}
			if w.failed && ui.Button(c, "再試行").Clicked() {
				go mygo.RunOnMain(func() { b.loadLoginWindow(w) })
			}
			if w.view != nil && ui.Button(c, "ログイン状態を確認").Clicked() {
				b.verifyLoginWindow(w)
			}
		})
		if w.status != "" {
			ui.Text(c, w.status).Wrap().Role(ui.RoleStatus)
		}
		if w.view != nil {
			ui.WebView(c, w.view).Grow(1).FillWidth().MinHeight(0)
		} else {
			ui.Text(c, "Windowsでは Microsoft Edge WebView2 Runtime が必要です。").Wrap()
		}
	})
}
