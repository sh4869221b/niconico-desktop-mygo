package main

import (
	"errors"
	"testing"

	"github.com/sh4869221b/niconico-mygo-shared/mygo"
)

func TestOfficialPageRejectsLateCreationFailure(t *testing.T) {
	b := &browser{win: new(mygo.Window), official: true, officialLoading: true}
	attempts := 0
	b.attachOfficialUsing(func(options mygo.WebViewOptions) (*mygo.WebView, error) {
		attempts++
		if !b.openingOfficial || !options.Page.Untrusted || options.Page.PreloadScript != "" || options.Page.DevTools != mygo.DevToolsDisabled {
			t.Fatal("unexpected official page options or lifecycle")
		}
		b.attachOfficialUsing(func(mygo.WebViewOptions) (*mygo.WebView, error) {
			t.Fatal("reentrant creation")
			return nil, nil
		})
		b.official = false
		b.status = "new native page"
		return nil, errors.New("late WebView failure")
	})
	if attempts != 1 || b.openingOfficial || b.status != "new native page" || b.web != nil {
		t.Fatal("an old creation attempt took over the new page")
	}
}

func TestWebViewEventsBelongOnlyToCurrentView(t *testing.T) {
	old, current := new(mygo.WebView), new(mygo.WebView)
	b := &browser{win: new(mygo.Window), web: current, official: true, loaded: true, officialLoading: true, status: "current"}
	b.failOfficialLoad(old, "old view")
	if b.status != "current" || !b.loaded || !b.officialLoading {
		t.Fatal("stale failure replaced the current page")
	}
	b.failOfficialLoad(current, "current failure")
	if b.status != "current failure" || b.loaded || b.officialLoading {
		t.Fatal("current failure was not shown")
	}
	p := &playerWindow{view: current, mode: webPlayback}
	b.player = p
	if !b.ownsPlayerPage(p, current) || b.ownsPlayerPage(p, old) || b.ownsPlayerPage(nil, current) {
		t.Fatal("wrong player or view accepted")
	}
	p.replaceFailedWebView = true
	if b.ownsPlayerPage(p, current) {
		t.Fatal("failed renderer kept control of the player")
	}
	p.replaceFailedWebView = false
	p.mode = nativePlayback
	if b.ownsPlayerPage(p, current) {
		t.Fatal("WebView still active in native mode")
	}
	p.mode = webPlayback
	b.closed = true
	if b.ownsPlayerPage(p, current) || b.ownsOfficial(current) {
		t.Fatal("closed window accepted an event")
	}
}
