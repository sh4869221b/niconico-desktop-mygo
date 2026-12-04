package main

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

type titleFixturePage struct {
	raw    string
	video  string
	title  string
	calls  int
	onEval func()
}

func (p *titleFixturePage) URL() string     { return p.raw }
func (p *titleFixturePage) IsLoading() bool { return false }
func (p *titleFixturePage) EvalContext(context.Context, string) (any, error) {
	p.calls++
	result := []any{p.raw, p.video, p.title}
	if p.onEval != nil {
		p.onEval()
	}
	if p.title == "" && p.calls%2 == 0 {
		return nil, nil
	}
	return result, nil
}

func TestOfficialPlayerPacesOnlyTheTitleLookupAndAcceptsLateMetadata(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.json")
	synctest.Test(t, func(t *testing.T) {
		route := routeFor(home + "watch/sm9")
		p := &playerWindow{document: playerDocument{loaded: true}}
		p.document.observe(route.target, route)
		page := &titleFixturePage{raw: route.target, video: "sm1"}
		queue := make(chan func(), 4)
		fallback := 0
		b := &browser{player: p, catalog: newCatalog(nil), libraryPath: path, dispatchCatalog: func(fn func()) { queue <- fn }}
		b.catalog.http.Transport = requestFunc(func(req *http.Request) (*http.Response, error) {
			fallback++
			if req.URL.Path != "/api/getthumbinfo/sm9" || req.Header.Get("Cookie") != "" {
				return nil, fmt.Errorf("unexpected metadata fixture request")
			}
			return testResponse(503, ""), nil
		})
		active := true
		tick := func() {
			route := routeFor(page.raw)
			p.document.observe(page.raw, route)
			b.observePlayerTitle(p, page, route, page.raw, func() bool { return active })
			synctest.Wait()
			select {
			case fn := <-queue:
				fn()
			default:
			}
		}
		for i := range 120 {
			page.title = ""
			if i%8 == 0 {
				page.title = "stale metadata"
			}
			tick()
			time.Sleep(webSourceInterval)
		}
		if page.calls != 30 || fallback != 3 || p.document.title != "" {
			t.Fatalf("120 ticks produced DOM=%d, HTTP=%d, accepted title=%q", page.calls, fallback, p.document.title)
		}
		tick()
		page.video, page.title = "sm9", "late correct title"
		for range 3 {
			time.Sleep(webSourceInterval)
			tick()
			if p.document.title != "" || page.calls != 31 {
				t.Fatal("pending title probe ran early")
			}
		}
		time.Sleep(webSourceInterval)
		tick()
		if page.calls != 32 || fallback != 3 || p.document.title != page.title ||
			len(b.data.History) != 1 || b.data.History[0].Title != page.title {
			t.Fatal("late title was not accepted and saved after HTTP retries were exhausted")
		}
		for range 4 {
			time.Sleep(webSourceInterval)
			tick()
		}
		if page.calls != 32 {
			t.Fatal("DOM polling continued after the title was set")
		}
		active = false
		page.raw = home + "watch/sm10"
		tick()
		if page.calls != 32 {
			t.Fatal("a closed player evaluated the next page")
		}
	})
}

func TestPlayerNewDocumentProbesImmediatelyWithoutAcceptingStaleDOM(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.json")
	synctest.Test(t, func(t *testing.T) {
		p := &playerWindow{document: playerDocument{loaded: true}}
		b := &browser{player: p, catalog: newCatalog(nil), libraryPath: path, dispatchCatalog: func(func()) {}}
		b.catalog.http.Transport = requestFunc(func(*http.Request) (*http.Response, error) { return testResponse(503, ""), nil })
		page := &titleFixturePage{raw: home + "watch/sm1", video: "sm1", title: "One"}
		tick := func() {
			route := routeFor(page.raw)
			p.document.observe(page.raw, route)
			b.observePlayerTitle(p, page, route, page.raw, func() bool { return true })
		}
		tick()
		page.raw = home + "watch/sm2"
		page.onEval = func() { page.raw = home + "watch/sm3" }
		tick()
		if page.calls != 2 || p.document.title != "" {
			t.Fatal("new video waited for the old timer or accepted the old watch response")
		}
		page.raw, page.onEval = home+"#nonvideo", nil
		tick()
		if page.calls != 2 {
			t.Fatal("non-video page ran a title evaluation")
		}
		page.raw, page.video, page.title = home+"watch/sm3", "sm3", "Three"
		tick()
		if page.calls != 3 || p.document.title != "Three" {
			t.Fatal("new document did not get its title on its first observation")
		}
	})
}
