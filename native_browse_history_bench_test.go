package main

import (
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

type browseHistoryFixture struct {
	app            *browser
	view           *ui.Tester
	callbacks      <-chan func()
	list, detail   screenRoute
	lists, details atomic.Int64
	failDetail     atomic.Bool
}

func newBrowseHistoryFixture() *browseHistoryFixture {
	list, lists := browseFixture(screenUser, 100)
	detail, details := browseFixture(screenVideo, 0)
	queue := make(chan func(), 1)
	f := &browseHistoryFixture{list: list, detail: detail, callbacks: queue}
	f.app = &browser{navigation: []screenRoute{routeFor(home)}, catalog: newCatalog(nil), dispatchCatalog: func(fn func()) { queue <- fn }}
	f.app.catalog.http.Transport = requestFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Host {
		case apiHost:
			f.lists.Add(1)
			return lists.http.Transport.RoundTrip(req)
		case "ext.nicovideo.jp":
			f.details.Add(1)
			if f.failDetail.Load() {
				return testResponse(500, "fixture failure"), nil
			}
			return details.http.Transport.RoundTrip(req)
		default:
			return nil, fmt.Errorf("unexpected browse fixture host %q", req.URL.Host)
		}
	})
	f.view = ui.NewTester(f.app.draw, 1260, 850)
	return f
}

func (f *browseHistoryFixture) settle(t testing.TB) {
	t.Helper()
	if f.app.busy {
		select {
		case complete := <-f.callbacks:
			complete()
		case <-time.After(5 * time.Second):
			t.Fatal("catalog response did not reach the UI")
		}
	}
	f.view.Frame()
}

func (f *browseHistoryFixture) click(t testing.TB, label string) {
	t.Helper()
	if err := f.view.Click(label); err != nil {
		t.Fatal(err)
	}
	f.settle(t)
}

func (f *browseHistoryFixture) openListAndDetail(t testing.TB) string {
	t.Helper()
	f.app.navigate(f.list.target)
	f.settle(t)
	if len(f.app.result.items) != 100 {
		t.Fatalf("initial list load: %v", f.app.resultErr)
	}
	row := f.app.result.items[0].title
	f.click(t, row)
	f.assertPage(t, f.detail, 0)
	return row
}

func (f *browseHistoryFixture) assertPage(t testing.TB, route screenRoute, count int) {
	t.Helper()
	if f.app.current() != route.target || len(f.app.result.items) != count || f.app.resultErr != nil || f.app.busy {
		t.Fatalf("expected %s with %d items, got %v, %d items, %v", route.target, count, f.app.current(), len(f.app.result.items), f.app.resultErr)
	}
}

func (f *browseHistoryFixture) leaveCacheRadius(t testing.TB) {
	t.Helper()
	for i := 1; i <= 5; i++ {
		r := f.list.withPage(i)
		f.app.navigate(r.target)
		f.settle(t)
		f.assertPage(t, r, 100)
	}
}

func (f *browseHistoryFixture) backToEvictedList(t testing.TB) {
	t.Helper()
	for range 6 {
		f.click(t, "戻る")
	}
	f.assertPage(t, f.list, 100)
}

func TestNativeBrowseHistoryFixtureLoadsOnlyMissingPages(t *testing.T) {
	f := newBrowseHistoryFixture()
	row := f.openListAndDetail(t)
	if f.lists.Load() != 1 || f.details.Load() != 1 {
		t.Fatal("unexpected cold requests")
	}
	f.click(t, "戻る")
	f.assertPage(t, f.list, 100)
	if f.lists.Load() != 1 || !f.view.Focused(row) {
		t.Fatal("back did not restore the cached list and selected row")
	}
	f.click(t, "進む")
	f.assertPage(t, f.detail, 0)
	if f.details.Load() != 1 || !f.view.HasText("動画") {
		t.Fatal("forward did not immediately restore the public detail")
	}
	// A revisit must not move the original expiry.
	visit := f.app.nativeVisit()
	fetched := time.Now().Add(-publicDetailHistoryTTL / 2)
	visit.page.publicDetailAt = fetched
	f.click(t, "戻る")
	f.click(t, "進む")
	if visit.page.publicDetailAt != fetched || f.details.Load() != 1 {
		t.Fatal("warm revisit extended or ignored the original freshness deadline")
	}
	visit.page.publicDetailAt = time.Now().Add(-publicDetailHistoryTTL)
	f.failDetail.Store(true)
	f.click(t, "戻る")
	f.click(t, "進む")
	if f.app.resultErr == nil || f.details.Load() != 2 || visit.hasPage {
		t.Fatal("expired detail masked a fresh error")
	}
	f.failDetail.Store(false)
	f.click(t, "再試行")
	f.assertPage(t, f.detail, 0)
	if f.lists.Load() != 1 || f.details.Load() != 3 {
		t.Fatal("retry disturbed the cached list")
	}
	f.leaveCacheRadius(t)
	f.lists.Store(0)
	f.details.Store(0)
	f.backToEvictedList(t)
	if f.lists.Load() != 1 || f.details.Load() != 1 {
		t.Fatal("back through the retained and evicted visits requested the wrong pages")
	}
}

func TestPublicDetailHistoryReloadAndLateResponse(t *testing.T) {
	f := newBrowseHistoryFixture()
	f.openListAndDetail(t)
	// A second visit to the same video asks the public endpoint again.
	f.app.navigate(f.list.target)
	f.settle(t)
	f.click(t, f.app.result.items[0].title)
	if f.details.Load() != 2 || f.app.nativeVisits[2].hasPage {
		t.Fatal("the new load did not retire the older copy")
	}
	if err := f.view.Click("更新"); err != nil {
		t.Fatal(err)
	}
	var apply func()
	select {
	case apply = <-f.callbacks:
	case <-time.After(5 * time.Second):
		t.Fatal("refresh did not reach the UI queue")
	}
	f.click(t, "戻る")
	apply()
	f.assertPage(t, f.list, 100)
	f.failDetail.Store(true)
	f.click(t, "進む")
	if f.details.Load() != 4 || f.app.resultErr == nil || f.app.nativeVisit().hasPage {
		t.Fatal("a late refresh resurrected a detail after navigation")
	}
	f.click(t, "戻る")
	f.click(t, "戻る")
	if f.details.Load() != 5 || f.app.resultErr == nil {
		t.Fatal("an earlier visit restored a superseded public response")
	}
}

func TestPublicDetailHistoryRequiresSmallMatchingResponse(t *testing.T) {
	for _, tc := range []struct {
		name, id     string
		padding      int
		valid, cache bool
	}{
		{"matched", "sm1", 0, true, true},
		{"missing ID", "", 0, true, false},
		{"different video", "sm2", 0, false, false},
		{"oversize detail", "sm1", publicDetailHistoryLimit, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBrowseHistoryFixture()
			transport := f.app.catalog.http.Transport
			f.app.catalog.http.Transport = requestFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host != "ext.nicovideo.jp" {
					return transport.RoundTrip(r)
				}
				if r.Header.Get("Cookie") != "" {
					t.Error("public detail sent credentials")
				}
				f.details.Add(1)
				body := "<nicovideo_thumb_response status=\"ok\"><thumb><video_id>" + tc.id + "</video_id><title>動画</title></thumb>" + strings.Repeat(" ", tc.padding) + "</nicovideo_thumb_response>"
				return testResponse(200, body), nil
			})
			f.app.navigate(f.list.target)
			f.settle(t)
			f.click(t, f.app.result.items[0].title)
			visit := f.app.nativeVisit()
			if (f.app.resultErr == nil) != tc.valid || visit.hasPage != tc.cache {
				t.Fatalf("initial error %v, cached %t", f.app.resultErr, visit.hasPage)
			}
			f.click(t, "戻る")
			f.click(t, "進む")
			want := int64(2)
			if tc.cache {
				want = 1
			}
			if f.details.Load() != want || (f.app.resultErr == nil) != tc.valid {
				t.Fatalf("return requested %d details, error %v", f.details.Load(), f.app.resultErr)
			}
		})
	}
}

func BenchmarkNativeBrowseHistory(b *testing.B) {
	b.Run("FirstListAndDetail", func(b *testing.B) {
		var lists, details int64
		for b.Loop() {
			f := newBrowseHistoryFixture()
			f.openListAndDetail(b)
			lists += f.lists.Load()
			details += f.details.Load()
		}
		reportBrowseRequests(b, lists, details)
	})
	b.Run("WarmBackForward", func(b *testing.B) {
		f := newBrowseHistoryFixture()
		f.openListAndDetail(b)
		f.lists.Store(0)
		f.details.Store(0)
		for b.Loop() {
			f.click(b, "戻る")
			f.assertPage(b, f.list, 100)
			f.click(b, "進む")
			f.assertPage(b, f.detail, 0)
		}
		reportBrowseRequests(b, f.lists.Load(), f.details.Load())
	})
	b.Run("BackToEvictedList", func(b *testing.B) {
		var lists, details int64
		for b.Loop() {
			b.StopTimer()
			f := newBrowseHistoryFixture()
			f.openListAndDetail(b)
			f.leaveCacheRadius(b)
			f.lists.Store(0)
			f.details.Store(0)
			b.StartTimer()
			f.backToEvictedList(b)
			lists += f.lists.Load()
			details += f.details.Load()
		}
		reportBrowseRequests(b, lists, details)
	})
}

func reportBrowseRequests(b *testing.B, lists, details int64) {
	b.ReportMetric(float64(lists)/float64(b.N), "list-requests/op")
	b.ReportMetric(float64(details)/float64(b.N), "detail-requests/op")
}
