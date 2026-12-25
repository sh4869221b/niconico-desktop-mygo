package main

import (
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/sh4869221b/niconico-mygo-shared/mygo"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

func TestSeriesVideoMetadataUpdatesRowsAndOpensTagSearch(t *testing.T) {
	headlessSynctest(t, func(t *testing.T) {
		const livePosted = "投稿日時：2026/11/29 20:10 +09:00"
		const snapshotPosted = "投稿日時：2026/11/30 10:25 +09:00"
		const notice = "タグ未取得（タイトルで詳細を開く）"
		const emptyNotice = "タグはありません。"
		const liveRow = `{"id":"sm9","title":"シリーズ動画A","registeredAt":"2026-11-29T20:10:00+09:00","tag":{"items":[{"name":"現在のタグ"}]}}`
		var catalogCalls, indexCalls int
		queue := make(chan func(), 8)
		allowIndex := make(chan struct{})
		b := &browser{
			win: new(mygo.Window), navigation: []screenRoute{routeFor(home)},
			catalog: newCatalog(nil), dispatchCatalog: func(fn func()) { queue <- fn },
			closeHelpAcknowledged: true,
		}
		b.catalog.http.Transport = requestFunc(func(req *http.Request) (*http.Response, error) {
			if req.Header.Get("Cookie") != "" {
				t.Fatal("unexpected session cookie")
			}
			switch req.URL.Host {
			case apiHost:
				catalogCalls++
				return testResponse(200, `{"meta":{"status":200},"data":{"items":[{"video":`+liveRow+`},
					{"video":{"id":"sm10","title":"シリーズ動画B","tags":[]}},
					{"video":{"id":"sm11","title":"シリーズ動画C","registeredAt":"2026-11-29T20:10:00+09:00"}},
					{"video":{"id":"sm12","title":"要マスク","requireSensitiveMasking":true}},
					{"video":{}}]}}`), nil
			case snapshotHost:
				indexCalls++
				q := req.URL.Query()
				if req.URL.Path != snapshotSearchPath || req.Header.Get("X-Frontend-Id") != "" ||
					q.Get("fields") != "contentId,tags,startTime" || q.Get("filters[contentId][0]") != "sm10" ||
					q.Get("filters[contentId][1]") != "sm11" || q.Get("_limit") != "2" || q.Has("filters[contentId][2]") {
					t.Fatalf("unexpected snapshot request: %s", req.URL)
				}
				select {
				case <-allowIndex:
				case <-req.Context().Done():
					return nil, req.Context().Err()
				}
				return testResponse(200, `{"meta":{"status":200},"data":[
					{"contentId":"sm11","tags":"索引のタグ","startTime":"2000-01-01T00:00:00Z"},
					{"contentId":"sm10","tags":"既存の空を置き換えない","startTime":"2026-11-30T10:25:00+09:00"}]}`), nil
			default:
				return nil, fmt.Errorf("unexpected fixture request: %v", req.URL)
			}
		})
		pump := func() {
			for {
				synctest.Wait()
				select {
				case fn := <-queue:
					fn()
				default:
					return
				}
			}
		}
		defer func() { b.cancelLoad(); pump() }()
		b.navigate(home + "user/123/series/456")
		pump()
		view := ui.NewTester(b.draw, 1100, 1100)
		if catalogCalls != 1 || indexCalls != 1 || b.busy || !view.HasText(livePosted) ||
			!view.HasText(notice) || !view.HasText(emptyNotice) || view.HasText(snapshotPosted) {
			t.Fatalf("initial list did not render independently of lookup: %v", view.Texts())
		}

		before := b.result.items
		close(allowIndex)
		pump()
		view.Frame()
		got := b.result
		if len(got.items) != 5 || !got.hasSnapshotTags || !got.hasSnapshotPosted ||
			!reflect.DeepEqual(got.items[2].tags, []string{"索引のタグ"}) ||
			got.items[0].sortMetrics["f"] != got.items[2].sortMetrics["f"] ||
			!got.items[1].tagsKnown || len(got.items[1].tags) != 0 || before[1].sortMetrics["f"] != "" ||
			before[2].tagsKnown || got.items[3].tagsKnown || !got.items[3].masked || got.items[4].link != "" {
			t.Fatalf("metadata merge replaced or mutated rows: %+v", got.items)
		}
		if _, ok := view.Access("タグ検索 現在のタグ"); !ok || !view.HasText(snapshotPosted) ||
			view.HasText("投稿日時：2000/01/01 00:00 +00:00") {
			t.Fatal(view.Texts())
		}
		b.closed = true // exercise route selection without loading search
		b.win = nil
		if err := view.Click("タグ検索 索引のタグ"); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(b.current(), home+"tag/") || b.navigation[b.index].key != "索引のタグ" {
			t.Fatalf("tag did not open exact tag search: %s", b.current())
		}
	})
}

func TestCatalogVideoMetadataLookupScope(t *testing.T) {
	for _, tc := range []struct {
		name, route, path, response string
		accountOnly, lookup         bool
	}{
		{"creator", "user/123/video", "/v3/users/123/videos", `{"items":[{"essential":{"id":"sm9","title":"作品"}}]}`, false, true},
		{"public mylist", "mylist/123", "/v2/mylists/123", `{"mylist":{"items":[{"video":{"id":"sm9","title":"作品"}}]}}`, false, true},
		{"own mylist", "my/mylist#/123", "/v1/users/me/mylists/123", `{"mylist":{"items":[{"video":{"id":"sm9","title":"作品"}}]}}`, true, false},
		{"account-only series", "user/123/series/456", "/v2/series/456", `{"items":[{"video":{"id":"sm9","title":"作品"}}]}`, true, false},
		{"series directory", "user/123/series", "/v1/users/123/series", `{"items":[{"id":456,"title":"シリーズ"}]}`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var snapshotCalls int
			c := newCatalog(func(string) (*http.Cookie, error) {
				return &http.Cookie{Name: "user_session", Value: "fixture", Secure: true}, nil
			})
			c.http.Transport = requestFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Host == snapshotHost {
					snapshotCalls++
					if req.Header.Get("Cookie") != "" || req.URL.Query().Get("filters[contentId][0]") != "sm9" {
						t.Fatalf("nonpublic request to index: %v", req.URL)
					}
					return testResponse(200, `{"meta":{"status":200},"data":[{"contentId":"sm9","tags":"索引"}]}`), nil
				}
				if req.URL.Host != apiHost || req.URL.Path != tc.path {
					t.Fatalf("unexpected path: %s", req.URL)
				}
				if req.Header.Get("Cookie") == "" && tc.accountOnly {
					return testResponse(http.StatusForbidden, ""), nil
				}
				return testResponse(200, `{"meta":{"status":200},"data":`+tc.response+`}`), nil
			})
			r := routeFor(home + tc.route)
			p, err := c.load(t.Context(), r)
			if err != nil || len(p.items) != 1 || p.supportsSnapshotLookup() != tc.lookup {
				t.Fatalf("list %+v (%v) was classified incorrectly: %+v", r, err, p)
			}
			p, outcome := c.enrichPublicSearchTags(t.Context(), p)
			if tc.lookup != (snapshotCalls == 1 && outcome == searchTagsUpdated) || !tc.lookup && snapshotCalls != 0 {
				t.Fatalf("unexpected metadata request: %d (%v)", snapshotCalls, outcome)
			}
			b := &browser{navigation: []screenRoute{r}, result: p, closed: true}
			view := ui.NewTester(b.draw, 1100, 700)
			_, hasTag := view.Access("タグ検索 索引")
			if hasTag != tc.lookup || !tc.lookup && strings.Contains(strings.Join(view.Texts(), " "), "スナップショット") ||
				r.kind == screenUserSeries && view.HasText("タグ未取得") {
				t.Fatal(view.Texts())
			}
		})
	}
}

func TestCollectionMetadataLookupBoundAndAbsentTags(t *testing.T) {
	p := catalogPage{snapshotVideoMetadata: true}
	for i := range snapshotVideoBatchSize + 5 {
		item, _ := makeVideo(fmt.Sprintf("sm%d", i+1), "作品", 0, 0, 0)
		p.items = append(p.items, item)
	}
	var calls int
	c := newCatalog(nil)
	c.http.Transport = requestFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		q := req.URL.Query()
		if q.Get("_limit") != "100" || q.Get("filters[contentId][99]") != "sm100" || q.Has("filters[contentId][100]") {
			t.Fatalf("metadata lookup unbounded: %v", req.URL)
		}
		return testResponse(200, `{"meta":{"status":200},"data":[
			{"contentId":"sm1","tags":"","startTime":"2026-11-30T10:25:00+09:00"},
			{"contentId":"sm2","tags":"破棄"},
			{"contentId":"sm2","tags":"重複"},
			{"contentId":"sm105","tags":"要求範囲外"}]}`), nil
	})
	got, outcome := c.enrichPublicSearchTags(t.Context(), p)
	if calls != 1 || outcome != searchTagsUpdated || got.hasSnapshotTags || !got.hasSnapshotPosted ||
		got.items[0].tagsKnown || got.items[1].tagsKnown || got.items[104].tagsKnown || p.items[0].details.posted != "" {
		t.Fatalf("bound or absence shown incorrectly: %d, %v", calls, outcome)
	}
}
