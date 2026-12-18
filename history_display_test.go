package main

import (
	"image"
	"path/filepath"
	"testing"
	"time"

	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

func TestPreviousViewInCatalog(t *testing.T) {
	for _, path := range []string{"search/test", "tag/test", "user/9/video", "mylist/42", "series/42", "watch/sm9"} {
		t.Run(path, func(t *testing.T) {
			watchedAt := time.Date(2026, 11, 28, 21, 34, 0, 0, time.Local)
			known := entry{URL: home + "watch/sm9", Kind: "動画", LastViewedAt: watchedAt}
			unknown := entry{URL: home + "watch/sm10", Kind: "動画"}
			r := routeFor(home + path)
			b := &browser{navigation: []screenRoute{r}, closed: true}
			b.data.History = []entry{known, unknown}
			if r.kind != screenVideo {
				b.result.items = []card{{link: known.URL, title: "日時あり"}, {link: unknown.URL, title: "日時未取得"}}
			}
			view := ui.NewTester(b.draw, 1260, 850)
			if !view.HasText("前回視聴日時：2026-11-28 21:34") {
				t.Fatal(view.Texts())
			}
			b.data.History = []entry{unknown}
			view.Frame()
			if view.HasText("前回視聴日時") {
				t.Fatal("missing or deleted history was displayed:", view.Texts())
			}
		})
	}
}

func TestPreviousViewStaysPreviousWhilePlaying(t *testing.T) {
	for _, mode := range []playbackMode{webPlayback, nativePlayback} {
		t.Run(string(mode), func(t *testing.T) {
			watchedAt := time.Date(2026, 11, 28, 21, 34, 0, 0, time.Local)
			e := entry{URL: home + "watch/sm9", Kind: "動画", Title: "前回の動画", LastViewedAt: watchedAt}
			p := &playerWindow{target: e.URL, mode: mode}
			b := &browser{player: p, libraryPath: filepath.Join(t.TempDir(), "library.json"), data: library{History: []entry{e}}}
			if err := saveLibrary(b.libraryPath, b.data); err != nil {
				t.Fatal(err)
			}
			if mode == nativePlayback {
				stream, err := ui.NewVideoPlayer(danmakuTestVideo{image.NewRGBA(image.Rect(0, 0, 40, 30))})
				if err != nil {
					t.Fatal(err)
				}
				defer stream.Close()
				p.native = &nativePlayer{stream: stream, recorded: true}
			}
			b.recordVideo(p, p.target, e.Title)
			b.recordVideo(p, p.target, e.Title+" (title update)")
			if b.lastViewedAt(e.URL).Equal(watchedAt) {
				t.Fatal("fixture did not record the current visit")
			}
			view := ui.NewTester(func(c *ui.Context) { b.drawPlayer(p, c) }, 1060, 700)
			const want = "前回視聴日時：2026-11-28 21:34"
			if !view.HasText(want) {
				t.Fatal(view.Texts())
			}
			if mode == nativePlayback {
				p.native.showOverview = true
				view.Frame()
				if !view.HasText(want) {
					t.Fatal("expanded overview did not show the previous visit:", view.Texts())
				}
			}
			b.changeLibrary(func(data *library) bool { data.History = nil; return true })
			view.Frame()
			if view.HasText("前回視聴日時") {
				t.Fatal("open player kept a deleted timestamp:", view.Texts())
			}
		})
	}
}

func TestPreviousViewHiddenForFirstPlayback(t *testing.T) {
	p := &playerWindow{target: home + "watch/sm9", mode: webPlayback}
	b := &browser{player: p, libraryPath: filepath.Join(t.TempDir(), "library.json")}
	b.recordVideo(p, p.target, "最初の再生")
	b.recordVideo(p, p.target, "最初の再生のタイトル更新")
	if b.lastViewedAt(p.target).IsZero() || !p.previousViewAt.IsZero() {
		t.Fatal("the new visit should be recorded but not labelled as a previous visit")
	}
	p.resumeHistory(p.target)
	b.recordVideo(p, p.target, "2回目の再生")
	if p.previousViewAt.IsZero() {
		t.Fatal("the next visit should snapshot the first visit")
	}
}

func TestUndoHistoryRemovalRestoresOnlySamePlaybackVisit(t *testing.T) {
	for _, next := range []string{"same visit", "restarted video", "different video"} {
		t.Run(next, func(t *testing.T) {
			previous := time.Date(2026, 11, 28, 21, 34, 0, 0, time.Local)
			e := entry{URL: home + "watch/sm9", Kind: "動画", Title: "動画", LastViewedAt: previous}
			p := &playerWindow{target: e.URL, mode: webPlayback}
			b := &browser{player: p, history: true, libraryPath: filepath.Join(t.TempDir(), "library.json"), data: library{History: []entry{e}}}
			if err := saveLibrary(b.libraryPath, b.data); err != nil {
				t.Fatal(err)
			}
			b.recordVideo(p, p.target, e.Title)
			current := b.lastViewedAt(e.URL)
			if current.IsZero() || current.Equal(previous) {
				t.Fatal("fixture did not record current playback")
			}
			b.remove(e)
			if !p.previousViewAt.IsZero() || !b.lastViewedAt(e.URL).IsZero() {
				t.Fatal("deletion did not clear the previous-view label or library entry")
			}
			switch next {
			case "restarted video":
				p.resumeHistory(e.URL)
				b.rememberPlayerPreviousView(p, e.URL)
			case "different video":
				p.resumeHistory(home + "watch/sm10")
				b.rememberPlayerPreviousView(p, home+"watch/sm10")
			}
			b.undoLibraryRemoval()
			if !b.lastViewedAt(e.URL).Equal(current) {
				t.Fatal("undo did not restore the last recorded visit to the library")
			}
			if next == "same visit" {
				if !p.previousViewAt.Equal(previous) {
					t.Fatal("undo did not restore the preceding visit in the open player")
				}
			} else if !p.previousViewAt.IsZero() {
				t.Fatal("undo applied a previous-view label to a different visit")
			}
		})
	}
}
