package main

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestPublicSearchFillsMissingTagsWithoutReplacingThePage(t *testing.T) {
	for _, mode := range []string{"検索", "タグ検索"} {
		t.Run(mode, func(t *testing.T) {
			b := browser{navigation: []screenRoute{routeFor(home)}, closed: true}
			b.searchInput.field = "レッツゴー！陰陽師"
			b.searchDefault.Sort = "v"
			view := ui.NewTester(b.draw, 1260, 850)
			if err := view.Click(mode); err != nil {
				t.Fatal(err)
			}
			route := b.navigation[b.index].withPage(1)
			c := newCatalog(func(string) (*http.Cookie, error) { return nil, errSignIn })
			calls, initialUpdates, tagUpdates := 0, 0, 0
			c.http.Transport = requestFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				q := req.URL.Query()
				switch req.URL.Host {
				case apiHost:
					key := "keyword"
					if mode == "タグ検索" {
						key = "tag"
					}
					if req.URL.Path != accountSearchPath || q.Get(key) != "レッツゴー！陰陽師" ||
						q.Get("page") != "2" || q.Get("sortKey") != "viewCount" || q.Get("sortOrder") != "desc" {
						t.Fatalf("ordinary search changed: %v", req.URL)
					}
					return testResponse(200, `{"meta":{"status":200},"data":{"totalCount":100,"items":[
						{"id":"sm9","title":"先頭"},
						{"id":"sm13","title":"未収録"},
						{"id":"sm10","title":"通常検索から取得","tags":["既存タグ"]},
						{"id":"sm11","title":"明示的に空","tags":[]},
						{"id":"sm12","title":"要マスク","requireSensitiveMasking":true},
						{"id":"sm14","title":"索引では空"},
						{"id":"sm15","title":"最後"}]}}`), nil
				case snapshotHost:
					if initialUpdates != 1 || req.URL.Path != snapshotSearchPath || req.Header.Get("Cookie") != "" ||
						req.Header.Get("X-Frontend-Id") != "" || !q.Has("q") || q.Get("q") != "" ||
						q.Has("targets") || q.Get("fields") != "contentId,tags" || q.Get("_limit") != "4" ||
						q.Get("filters[contentId][0]") != "sm9" || q.Get("filters[contentId][1]") != "sm13" ||
						q.Get("filters[contentId][2]") != "sm14" || q.Get("filters[contentId][3]") != "sm15" ||
						q.Has("filters[contentId][4]") {
						t.Fatalf("unexpected batch or results were delayed: %v", req.URL)
					}
					return testResponse(200, `{"meta":{"status":200},"data":[
						{"contentId":"sm15","tags":"ゲーム"},
						{"contentId":"sm12","tags":"マスク対象のタグ"},
						{"contentId":"sm14","tags":""},
						{"contentId":"sm9","tags":"陰陽師 公式"}]}`), nil
				default:
					t.Fatalf("unexpected request: %v", req.URL)
					return nil, nil
				}
			})

			var original catalogPage
			epoch := b.epoch
			c.loadNativePage(t.Context(), route, func(page catalogPage, err error) {
				if err != nil {
					t.Fatal(err)
				}
				initialUpdates++
				original = page
				b.presentNativeResult(page, nil)
			}, func(page catalogPage) {
				tagUpdates++
				b.closed = false
				defer func() { b.closed = true }()
				if !b.applySearchTagUpdate(epoch, page) {
					t.Fatal("tag update was discarded")
				}
			})
			r := b.result
			if calls != 2 || initialUpdates != 1 || tagUpdates != 1 || r.searchMode != publicSearchMode ||
				!r.more || !r.hasSnapshotTags || r.total != original.total || r.rawCount != original.rawCount {
				t.Fatalf("page metadata changed or unexpected request count: %+v, %d", r, calls)
			}
			for i, old := range original.items {
				if old.link != r.items[i].link || old.title != r.items[i].title {
					t.Fatal("tag batch changed result identity or ranking")
				}
			}
			if original.items[0].tagsKnown || !reflect.DeepEqual(r.items[0].tags, []string{"陰陽師", "公式"}) ||
				r.items[1].tagsKnown || !reflect.DeepEqual(r.items[2].tags, []string{"既存タグ"}) ||
				!r.items[3].tagsKnown || len(r.items[3].tags) != 0 || r.items[4].tagsKnown ||
				r.items[5].tagsKnown || !reflect.DeepEqual(r.items[6].tags, []string{"ゲーム"}) {
				t.Fatalf("unexpected tag merge: %+v", r.items)
			}
			if visit := b.nativeVisit(); !visit.hasPage || !visit.page.hasSnapshotTags {
				t.Fatal("history will not reuse the enriched page")
			}
			view.Frame()
			if _, ok := view.Access("タグ検索 陰陽師"); !ok || !view.HasText("一部のタグはスナップショットの索引から取得しました。") ||
				!view.HasText("公開検索の結果です。") {
				t.Fatal(view.Texts())
			}
			if err := view.Click("タグ検索 陰陽師"); err != nil {
				t.Fatal(err)
			}
			selected := b.navigation[b.index]
			if selected.link != home+"tag/%E9%99%B0%E9%99%BD%E5%B8%AB?sort=v" || selected.page != 0 {
				t.Fatalf("tag button did not open a remembered-sort exact search: %+v", selected)
			}
		})
	}
}

func TestSearchTagBatchBoundAndFailure(t *testing.T) {
	ctx := t.Context()
	page := catalogPage{searchMode: publicSearchMode}
	for i := range searchPageSize + 5 {
		item, _ := makeVideo(fmt.Sprintf("sm%d", i+1), "作品", 0, 0, 0)
		page.items = append(page.items, item)
	}
	c := newCatalog(nil)
	calls := 0
	c.http.Transport = requestFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		q := req.URL.Query()
		if q.Get("_limit") != "32" || q.Get("filters[contentId][31]") != "sm32" || q.Has("filters[contentId][32]") {
			t.Fatal("batch was not limited to one page")
		}
		return testResponse(429, ""), nil
	})
	if got, changed := c.enrichPublicSearchTags(ctx, page); changed || calls != 1 || !reflect.DeepEqual(got, page) {
		t.Fatal("failed batch changed the page or made extra requests")
	}
	for _, mode := range []string{"ログイン検索", "スナップショット検索"} {
		p := page
		p.searchMode = mode
		if _, changed := c.enrichPublicSearchTags(ctx, p); changed || calls != 1 {
			t.Fatalf("%s unexpectedly requested tags", mode)
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, changed := c.enrichPublicSearchTags(ctx, page); changed || calls != 1 {
		t.Fatal("canceled page made another request")
	}
}

func TestSearchTagBatchCancelsAndIgnoresOldPage(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	item, _ := makeVideo("sm9", "作品", 0, 0, 0)
	page := catalogPage{searchMode: publicSearchMode, items: []card{item}}
	c := newCatalog(nil)
	c.http.Transport = requestFunc(func(req *http.Request) (*http.Response, error) {
		if deadline, ok := req.Context().Deadline(); !ok || deadline.IsZero() {
			t.Fatal("batch has no timeout")
		}
		cancel()
		<-req.Context().Done()
		return testResponse(200, `{"meta":{"status":200},"data":[{"contentId":"sm9","tags":"陰陽師"}]}`), nil
	})
	if _, changed := c.enrichPublicSearchTags(ctx, page); changed {
		t.Fatal("a canceled response applied tags")
	}
	b := browser{epoch: 2, result: catalogPage{title: "次の画面"}}
	if b.applySearchTagUpdate(1, page) || b.result.title != "次の画面" {
		t.Fatal("old tag update replaced the next page")
	}
}
