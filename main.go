package main

import (
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/sh4869221b/niconico-desktop-mygo/internal/nicourl"
	"github.com/sh4869221b/niconico-mygo-shared/mygo"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

const appName = "Niconico Desktop MyGo"

// Set by the release workflow. It does not change the WebView2 profile name.
var version = "dev"

func main() {
	mygo.App.SetName(appName)
	// Read local files while MyGo initializes its platform backend. Only
	// the UI thread owns the browser after receiving it from the worker.
	ready := make(chan *browser, 1)
	go func() {
		dir, err := os.UserConfigDir()
		if err != nil {
			dir = ""
		}
		ready <- newBrowser(dir)
	}()
	initial := initialPage(os.Args[1:])
	mygo.App.WhenReady(func() {
		b := <-ready
		b.start(initial)
	})
	if err := mygo.App.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func initialPage(args []string) string {
	if len(args) > 0 && nicourl.ParseNavigation(args[0]) != nil {
		return args[0]
	}
	return home
}

func (b *browser) start(initial string) {
	b.win = mygo.NewWindow(mygo.WindowOptions{
		StateKey: "main", Title: appName + " " + version, Width: 1260, Height: 850, MinWidth: 640, MinHeight: 520,
		Content: ui.View(b.draw), Page: mygo.PageOptions{DevTools: mygo.DevToolsDisabled},
	})
	_ = b.win.SetIcon(appIconPNG)
	if b.storeWarning == "" {
		b.startLibrarySaves(mygo.RunOnMain)
	}
	b.startNativeAudioSaves(mygo.RunOnMain)
	b.startCommentNGSaves(mygo.RunOnMain)
	b.startNativeQualitySaves(mygo.RunOnMain)
	b.bindShutdown()
	session := mygo.NewSession("niconico-desktop-mygo")
	b.session = session
	b.catalog = newCatalog(func(target string) (*http.Cookie, error) {
		return readSessionCookie(session.Cookies.List, target, time.Now())
	})
	b.thumbnails = newThumbnails(func() {
		if !b.closed {
			b.win.Invalidate()
		}
	})
	b.openNative(routeFor(home), true)
	b.checkLogin()
	if initial != home {
		b.navigate(initial)
	}
}

// Ordinary window close and application quit both wait for pending saves.
// A system shutdown uses the separate bounded session-ending path.
func (b *browser) bindShutdown() {
	b.win.OnClose(func(event *mygo.CloseEvent) {
		if !b.requestAppSaveClose(b.win.Close) {
			event.PreventDefault()
		}
	})
	removeQuitListener := mygo.App.OnBeforeQuit(func(event *mygo.QuitEvent) {
		if event.SessionEnding {
			b.librarySessionEnding = true
			b.nativeAudioSaves.finishSession()
			return
		}
		if !b.requestAppSaveClose(b.win.Close) {
			event.PreventDefault()
		}
	})
	b.win.OnClosed(func() { b.shutdown(removeQuitListener) })
}

// Revoke UI ownership before closing child windows. Their close callbacks
// and pending worker results must not reopen the player or restart a save.
func (b *browser) shutdown(removeQuitListener func()) {
	if b.closed {
		return
	}
	b.closed = true
	if w := b.settingsWindow; w != nil {
		w.Close()
	}
	if w := b.loginWindow; w != nil {
		w.win.Close()
	}
	removeQuitListener()
	if b.loginCancel != nil {
		b.loginCancel()
	}
	b.cancelLoad()
	if play := b.player; play != nil {
		play.win.Close()
	}
	if b.librarySaves != nil {
		close(b.librarySaves.queue.stop)
	}
}
