package main

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestSearchTagAvailabilityThroughBrowseUI(t *testing.T) {
	const keyword = "レッツゴー！陰陽師"
	const detailTag = "陰陽師"
	const title = "新・豪血寺一族 -煩悩解放 - レッツゴー！陰陽師"
	const unknown = "タグ未取得（タイトルで詳細を開く）"
	const empty = "タグはありません。"
	const posted = "投稿日時：2026/11/28 21:34 +09:00"
	for _, endpoint := range []string{"通常検索", "スナップショット"} {
		for _, mode := range []string{"search", "tag"} {
			t.Run(endpoint+"/"+mode, func(t *testing.T) {
				searchCalls, detailCalls := 0, 0
				c := newCatalog(nil)
				c.http.Transport = requestFunc(func(req *http.Request) (*http.Response, error) {
					q := req.URL.Query()
					switch req.URL.Host {
					case apiHost:
						searchCalls++
						key := "keyword"
						if mode == "tag" {
							key = "tag"
						}
						if req.URL.Path != accountSearchPath || q.Get(key) != keyword ||
							q.Get("sortKey") != "viewCount" || q.Get("sortOrder") != "desc" {
							t.Fatalf("unexpected search request: %v", req.URL)
						}
						if endpoint == "スナップショット" {
							return testResponse(503, ""), nil
						}
						return testResponse(200, `{"meta":{"status":200},"data":{"items":[
							{"id":"sm9","title":"`+title+`"},
							{"id":"sm10","title":"タグ付き","registeredAt":"2026-11-28T21:34:56+09:00","tag":{"items":[{"name":"音楽"}]}},
							{"id":"sm11","title":"タグ未設定","tags":[]}]}}`), nil
					case "snapshot.search.nicovideo.jp":
						searchCalls++
						targets := "title,description,tags"
						if mode == "tag" {
							targets = "tagsExact"
						}
						fields := strings.Split(q.Get("fields"), ",")
						if endpoint != "スナップショット" || q.Get("q") != keyword || q.Get("targets") != targets ||
							q.Get("_sort") != "-viewCounter" || !slices.Contains(fields, "tags") || slices.Contains(fields, "tagsExact") {
							t.Fatalf("unexpected snapshot request: %v", req.URL)
						}
						return testResponse(200, `{"meta":{"status":200},"data":[
							{"contentId":"sm9","title":"`+title+`","tags":null},
							{"contentId":"sm10","title":"タグ付き","startTime":"2026-11-28T21:34:56+09:00","tags":"音楽 ゲーム"},
							{"contentId":"sm11","title":"タグ未設定","tags":""}]}`), nil
					case "ext.nicovideo.jp":
						detailCalls++
						if req.URL.Path != "/api/getthumbinfo/sm9" {
							t.Fatalf("unexpected detail request: %v", req.URL)
						}
						return testResponse(200, `<r status="ok"><thumb><video_id>sm9</video_id><title>`+title+`</title><tags domain="jp"><tag>陰陽師</tag></tags></thumb></r>`), nil
					default:
						t.Fatalf("unexpected host: %v", req.URL)
						return nil, nil
					}
				})

				// Drive the normal search buttons, then load the route selected by the UI.
				// The tester owns dispatch, so no event loop or external network is needed.
				b := &browser{navigation: []screenRoute{routeFor(home)}, closed: true}
				b.searchInput.field = keyword
				// Use the same Snapshot-compatible sort for successful and failed
				// ordinary searches. The sort alone must not select Snapshot.
				b.searchDefault.Sort = "v"
				view := ui.NewTester(b.draw, 1260, 850)
				button := "検索"
				if mode == "tag" {
					button = "タグ検索"
				}
				if err := view.Click(button); err != nil {
					t.Fatal(err)
				}
				r := b.navigation[b.index]
				p, err := c.load(t.Context(), r)
				if err != nil {
					t.Fatal(err)
				}
				b.presentNativeResult(p, nil)
				view.Frame()
				wantMode, wantNotice := "公開検索", "公開検索の結果です。"
				if endpoint == "スナップショット" {
					wantMode, wantNotice = "スナップショット検索", "スナップショット検索に切り替えました。"
				}
				if p.searchMode != wantMode || !view.HasText(wantNotice) {
					t.Fatalf("unexpected search source %q: %v", p.searchMode, view.Texts())
				}
				if !view.HasText(unknown) || !view.HasText(empty) || !view.HasText(posted) {
					t.Fatal(view.Texts())
				}
				if _, ok := view.AccessNamed("タグ検索 音楽"); !ok {
					t.Fatal("tags supplied by the search response were not shown")
				}
				if _, ok := view.AccessNamed("タグ検索 " + detailTag); ok || detailCalls != 0 {
					t.Fatal("search read or showed detail metadata")
				}
				wantCalls := 1
				if endpoint == "スナップショット" {
					wantCalls = 2 // The existing fallback follows a 503.
				}
				if searchCalls != wantCalls {
					t.Fatalf("search made %d requests, want %d", searchCalls, wantCalls)
				}
				if err := view.Click(title); err != nil {
					t.Fatal(err)
				}
				r = b.navigation[b.index]
				if r.kind != screenVideo || r.key != "sm9" {
					t.Fatalf("detail action opened %+v", r)
				}
				p, err = c.load(t.Context(), r)
				if err != nil {
					t.Fatal(err)
				}
				b.presentNativeResult(p, nil)
				view.Frame()
				if _, ok := view.AccessNamed("タグ検索 " + detailTag); !ok || detailCalls != 1 {
					t.Fatalf("detail tag not visible, requests %d: %v", detailCalls, view.Texts())
				}
			})
		}
	}
}

func TestSearchPostedDateNotDuplicatedWhenSortedByPostedDate(t *testing.T) {
	const posted = "投稿日時：2026/11/28 21:34 +09:00"
	r := routeFor(home + "search/test?sort=f")
	dated := card{link: home + "watch/sm9", title: "日時あり", sortMetrics: searchMetrics("2026-11-28T21:34:56+09:00", "", nil, nil)}
	undated := card{link: home + "watch/sm10", title: "日時なし", sortMetrics: searchMetrics("invalid", "", nil, nil)}
	b := &browser{navigation: []screenRoute{r}, result: catalogPage{items: []card{dated, undated}}, closed: true}
	view := ui.NewTester(b.draw, 1260, 850)
	count := 0
	for _, label := range view.Texts() {
		if strings.HasPrefix(label, "投稿日時：") {
			if label != posted {
				t.Fatalf("unexpected date %q", label)
			}
			count++
		}
	}
	if count != 1 {
		t.Fatalf("got %d posting dates, want 1: %v", count, view.Texts())
	}
}

func TestMissingAndEmptyDetailTags(t *testing.T) {
	for _, tc := range []struct {
		name, xml, want string
		status          int
	}{
		{"omitted", "", "タグ情報を取得できませんでした。", 200},
		{"explicitly empty", `<tags domain="jp"/>`, "タグはありません。", 200},
		{"unreadable", `<tags domain="jp"><tag/></tags>`, "タグ情報を取得できませんでした。", 200},
		{"request failed", "", "HTTP 503", 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newCatalog(nil)
			c.http.Transport = requestFunc(func(*http.Request) (*http.Response, error) {
				return testResponse(tc.status, `<r status="ok"><thumb><video_id>sm9</video_id><title>動画</title>`+tc.xml+`</thumb></r>`), nil
			})
			r := routeFor(home + "watch/sm9")
			p, err := c.load(t.Context(), r)
			if (err != nil) != (tc.status != 200) {
				t.Fatal(err)
			}
			b := &browser{navigation: []screenRoute{r}, result: p, resultErr: err, closed: true}
			view := ui.NewTester(b.draw, 1000, 700)
			if !view.HasText(tc.want) || tc.status != 200 && view.HasText("タグはありません。") {
				t.Fatal(view.Texts())
			}
		})
	}
}
