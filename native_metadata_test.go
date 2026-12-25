package main

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sh4869221b/niconico-mygo-shared/danmaku"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

func TestMetadataRetryControlsPreservePlaybackAndBrowsing(t *testing.T) {
	s, err := testNativePlaybackStream()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.Pause()
	s.Seek(12 * time.Second)
	n := &nativePlayer{stream: s, recorded: true, tagFailed: true, commentsFailed: true, tagNotice: "タグを取得できませんでした。", commentNotice: "コメントを取得できませんでした。", follow: commentFollow{manual: true}}
	p := &playerWindow{native: n}
	b := &browser{player: p}
	v := ui.NewTester(func(c *ui.Context) { b.drawPlayer(p, c) }, 960, 560)
	for _, label := range []string{"タグを再取得", "コメントを再取得"} {
		if _, ok := v.Find(label); !ok {
			t.Fatalf("missing %s", label)
		}
	}
	n.stagedComments = &nativeCommentData{rows: []timedComment{{Body: "retried"}}}
	v.Frame()
	if s.Position() != 12*time.Second || s.Playing() || !n.follow.manual || len(n.commentRows) != 1 {
		t.Fatal("installing retry results disturbed playback/manual browsing")
	}
}

func TestMetadataRejectsStalePlayerVideoAndGeneration(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r := routeFor(home + "watch/sm9")
	n := &nativePlayer{metadataCtx: ctx, metadataRoute: r, tagGeneration: 2, commentGeneration: 3}
	p := &playerWindow{native: n, target: r.target}
	b := &browser{player: p}
	if !b.acceptsNativeMetadata(p, n, true, 2) || !b.acceptsNativeMetadata(p, n, false, 3) {
		t.Fatal("rejected current request")
	}
	if b.acceptsNativeMetadata(p, n, true, 1) || b.acceptsNativeMetadata(p, n, false, 2) {
		t.Fatal("accepted old generation")
	}
	p.target = home + "watch/sm12"
	if b.acceptsNativeMetadata(p, n, true, 2) {
		t.Fatal("accepted different video")
	}
	p.target = r.target
	p.native = &nativePlayer{}
	if b.acceptsNativeMetadata(p, n, true, 2) {
		t.Fatal("accepted replaced player")
	}
	p.native = n
	cancel()
	if b.acceptsNativeMetadata(p, n, true, 2) {
		t.Fatal("accepted cancelled request")
	}
}

func TestNativeCommentsStartOnlyWhenDisplayed(t *testing.T) {
	for _, test := range []struct {
		name, danmaku, reveal string
		hideList, reduce      bool
		requestsBeforeDraw    int
		requestsAfterDraw     int
	}{
		{name: "both visible", requestsBeforeDraw: 1, requestsAfterDraw: 1},
		{name: "list only", danmaku: "hide", requestsBeforeDraw: 1, requestsAfterDraw: 1},
		{name: "explicit danmaku only", danmaku: "show", hideList: true, reduce: true, requestsBeforeDraw: 1, requestsAfterDraw: 1},
		{name: "system danmaku only", hideList: true, requestsAfterDraw: 1},
		{name: "system hides both", hideList: true, reduce: true, reveal: "コメント一覧"},
		{name: "explicitly hides both", danmaku: "hide", hideList: true, reveal: "弾幕を表示"},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			headlessSynctest(t, func(t *testing.T) {
				b, p, n, pump, requests := nativeCommentDemandFixture(t, dir)
				b.nativeDisplay = nativeDisplayPreferences{Danmaku: test.danmaku, HideComments: test.hideList}
				b.fetchVisibleNativeComments(p, n)
				pump()
				if got := requests(); got != test.requestsBeforeDraw {
					t.Fatalf("before first draw: %d comment requests, want %d", got, test.requestsBeforeDraw)
				}
				view := ui.NewTesterWith(func(c *ui.Context) { b.drawPlayer(p, c) }, 960, 560,
					ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: test.reduce}})
				pump()
				view.Frame()
				if got := requests(); got != test.requestsAfterDraw {
					t.Fatalf("after first draw: %d comment requests, want %d", got, test.requestsAfterDraw)
				}
				if test.reveal != "" {
					if !p.native.stream.Ready() || len(n.allComments) != 0 || n.commentGeneration != 0 {
						t.Fatal("hidden comments affected video readiness or were prepared early")
					}
					for range 3 {
						if err := view.Click(test.reveal); err != nil {
							t.Fatal(err)
						}
						pump()
						view.Frame()
					}
				}
				if requests() != 1 || n.commentGeneration != 1 || len(n.allCues) != 1 || len(n.commentRows) != 1 {
					t.Fatal("visible comments did not load and install exactly once")
				}
				n.stream.Pause()
				n.stream.Seek(12 * time.Second)
				view.Frame()
				if requests() != 1 || n.stream.Position() != 12*time.Second || n.stream.Playing() {
					t.Fatal("seeking caused another request or interrupted pause")
				}
			})
		})
	}
}

func TestNativeCommentDemandKeepsExplicitRetryAndRejectsReplacedAttempts(t *testing.T) {
	dir := t.TempDir()
	headlessSynctest(t, func(t *testing.T) {
		b, p, n, pump, successes := nativeCommentDemandFixture(t, dir)
		b.nativeDisplay = nativeDisplayPreferences{Danmaku: "hide", HideComments: true}
		good := http.DefaultTransport
		retryRelease := make(chan struct{})
		defer close(retryRelease)
		attempts := 0
		http.DefaultTransport = requestFunc(func(req *http.Request) (*http.Response, error) {
			attempts++
			if attempts == 1 {
				return testResponse(503, `{}`), nil
			}
			<-retryRelease
			return good.RoundTrip(req)
		})
		view := ui.NewTester(func(c *ui.Context) { b.drawPlayer(p, c) }, 960, 560)
		click := func(label string) {
			t.Helper()
			if err := view.Click(label); err != nil {
				t.Fatal(err)
			}
		}
		click("コメント一覧")
		pump()
		view.Frame()
		if attempts != 1 || !n.commentsFailed || !view.HasText("コメントを再取得") {
			t.Fatal("first display did not expose the normal comment retry")
		}
		click("コメント一覧")
		click("コメント一覧")
		pump()
		if attempts != 1 {
			t.Fatal("reopening the list automatically retried a failed request")
		}
		click("コメントを再取得")
		pump()
		if attempts != 2 || !n.commentsLoading {
			t.Fatal("explicit retry did not use the existing request path")
		}
		p.stopNative()
		// A quality switch keeps both visibility flags on a new attempt.
		next := newNativeAttempt(n.metadataRoute, 0, false, func() {})
		(&nativeQualityState{hideCommentPanel: true}).apply(next)
		next.metadataCtx, next.metadataRoute, next.metadataWatch = n.metadataCtx, n.metadataRoute, n.metadataWatch
		p.native = next
		b.fetchVisibleNativeComments(p, next)
		pump()
		if attempts != 2 || next.commentGeneration != 0 {
			t.Fatal("the replacement requested hidden comments")
		}
		retryRelease <- struct{}{}
		pump()
		if successes() != 1 || n.stagedComments != nil || next.stagedComments != nil {
			t.Fatal("a response from the closed attempt reached a player")
		}
	})
}

func nativeCommentDemandFixture(t *testing.T, dir string) (*browser, *playerWindow, *nativePlayer, func(), func() int) {
	return nativeCommentDemandWithData(t, dir, `{"meta":{"status":200},"data":{"threads":[{"comments":[{"body":"Synthetic","vposMs":12000}]}]}}`)
}

func nativeCommentDemandWithData(t *testing.T, dir, data string) (*browser, *playerWindow, *nativePlayer, func(), func() int) {
	t.Helper()
	s, err := testNativePlaybackStream()
	if err != nil {
		t.Fatal(err)
	}
	previousTransport := http.DefaultTransport
	t.Cleanup(func() {
		http.DefaultTransport = previousTransport
		s.Close()
	})
	requests := 0
	http.DefaultTransport = requestFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "public.nvcomment.nicovideo.jp" || req.URL.Path != "/v1/threads" || req.Method != http.MethodPost {
			return nil, fmt.Errorf("unexpected fixture request")
		}
		requests++
		return testResponse(200, data), nil
	})
	queue := make(chan func(), 4)
	r := routeFor(home + "watch/sm9")
	n := newNativeAttempt(r, 0, false, func() {})
	n.stream, n.recorded, n.loadingStream = s, true, false
	n.metadataCtx, n.metadataRoute = t.Context(), r
	n.metadataWatch.Comment.NVComment.Server = "https://public.nvcomment.nicovideo.jp"
	n.metadataWatch.Comment.NVComment.Params = []byte("{}")
	n.metadataWatch.Comment.NVComment.ThreadKey = "synthetic"
	p := &playerWindow{native: n, target: r.target}
	b := &browser{player: p, playbackPath: filepath.Join(dir, "playback.json"), dispatchCatalog: func(fn func()) { queue <- fn }}
	return b, p, n, func() {
		for {
			synctest.Wait()
			select {
			case callback := <-queue:
				callback()
			default:
				return
			}
		}
	}, func() int { return requests }
}

func TestNativeCommentBurstFromPlayerToggle(t *testing.T) {
	dir := t.TempDir()
	data := commentReplayJSON(nativeCommentLimit+3, 40, 112, "Unique")
	headlessSynctest(t, func(t *testing.T) {
		b, p, n, pump, requests := nativeCommentDemandWithData(t, dir, data)
		n.metadataWatch.Video.ID = "sm9"
		b.nativeDisplay = nativeDisplayPreferences{Danmaku: "hide", HideComments: true}
		n.stream.Pause()
		view := ui.NewTester(func(c *ui.Context) { b.drawPlayer(p, c) }, 1280, 720)
		pump()
		if requests() != 0 {
			t.Fatal("loaded hidden comments")
		}
		for _, toggle := range []string{"弾幕を表示", "コメント一覧"} {
			if err := view.Click(toggle); err != nil {
				t.Fatal(err)
			}
			pump()
			view.Frame()
			if requests() != 1 || !n.stream.Paused() || n.stream.Position() != 0 ||
				len(n.commentRows) != nativeCommentLimit || len(n.comments) != nativeCommentLimit ||
				len(n.danmaku.Active) != 133 {
				t.Fatalf("%s: requests=%d rows=%d cues=%d active=%d at %v", toggle, requests(),
					len(n.commentRows), len(n.comments), len(n.danmaku.Active), n.stream.Position())
			}
		}
		if n.allComments[0].Commands != nil || n.allComments[0].Body != "弾幕テスト 0000！\n　歌詞" ||
			n.allComments[1].Body != "弾幕テスト 0003！" || n.allComments[0].author.ID != "1" {
			t.Fatal("the player lost the original tie order, body or author")
		}
		for _, visible := range []bool{false, true} {
			if err := view.Click("弾幕を表示"); err != nil {
				t.Fatal(err)
			}
			pump()
			view.Frame()
			if n.showComments != visible || !n.stream.Paused() || n.stream.Position() != 0 ||
				requests() != 1 || len(n.danmaku.Active) != 133 || len(n.danmaku.Layouts) != 133 {
				t.Fatal("toggling the overlay disturbed paused playback or reloaded comments")
			}
			for i, layout := range n.danmaku.Layouts {
				item := n.danmaku.Active[i]
				// A moving cue exactly at its start is still to the
				// right of the viewport and needs no painted layout.
				painted := visible && (item.Style.Position != danmaku.Scroll || item.Start < 0)
				if !visible && layout != (ui.LabelLayout{}) || painted && layout == (ui.LabelLayout{}) {
					t.Fatalf("unexpected layout at index %d, visible=%t, start=%d", i, visible, item.Start)
				}
			}
		}
	})
}
