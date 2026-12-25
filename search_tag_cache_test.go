package main

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

func TestSignedInSearchReusesPublicTagsAcrossQueries(t *testing.T) {
	for _, overlap := range []int{0, 16, 24} {
		t.Run(strconv.Itoa(overlap), func(t *testing.T) {
			headlessSynctest(t, func(t *testing.T) {
				const latency = 40 * time.Millisecond
				b, view, pump := newTagBackFixture(t, nil)
				var batches []int
				var queries []string
				b.catalog = newCatalog(func(string) (*http.Cookie, error) {
					return &http.Cookie{Name: "user_session", Value: "synthetic", Secure: true}, nil
				})
				b.catalog.http.Transport = requestFunc(func(req *http.Request) (*http.Response, error) {
					params := req.URL.Query()
					var rows []string
					switch req.URL.Host {
					case apiHost:
						keyword := params.Get("keyword")
						if req.Header.Get("Cookie") == "" || keyword != "first" && keyword != "second" {
							return nil, fmt.Errorf("unexpected primary fixture request")
						}
						queries = append(queries, keyword)
						for i := range 24 {
							id := 100 + i
							if keyword == "second" && i >= overlap {
								id = 200 + i
							}
							rows = append(rows, fmt.Sprintf(`{"id":"sm%d","title":"Fixture %d"}`, id, i))
						}
						return testResponse(200, `{"meta":{"status":200},"data":{"items":[`+strings.Join(rows, ",")+`]}}`), nil
					case snapshotHost:
						if req.Header.Get("Cookie") != "" || req.Header.Get("X-Frontend-ID") != "" || params.Get("q") != "" {
							return nil, fmt.Errorf("public index received search terms or session headers")
						}
						count, _ := strconv.Atoi(params.Get("_limit"))
						batches = append(batches, count)
						time.Sleep(latency)
						for i := range count {
							id := params.Get(fmt.Sprintf("filters[contentId][%d]", i))
							rows = append(rows, fmt.Sprintf(`{"contentId":"%s","tags":"indexed-%s alpha beta"}`, id, id))
						}
						return testResponse(200, `{"meta":{"status":200},"data":[`+strings.Join(rows, ",")+`]}`), nil
					}
					return nil, fmt.Errorf("unexpected fixture host")
				})

				b.searchInput.field = "first"
				clickTagBackFixture(t, view, "検索", pump)
				firstStart := time.Now()
				if view.HasText("indexed-sm100") || !slices.Equal(batches, []int{24}) {
					t.Fatalf("first search did not wait for its public response: %v", batches)
				}
				time.Sleep(latency)
				pump()
				if _, found := view.Access("タグ検索 indexed-sm100"); !found || time.Since(firstStart) != latency {
					t.Fatal("first search did not render its tags after the fixture response")
				}
				clickTagBackFixture(t, view, "キーワード、タグ、動画IDまたはURL", pump)
				view.Key(ui.Ctrl, ui.KeyA)
				view.Type("second")
				clickTagBackFixture(t, view, "検索", pump)
				secondStart := time.Now()
				if !slices.Equal(queries, []string{"first", "second"}) || len(b.result.items) != 24 {
					t.Fatalf("both primary searches must run: %v, %d rows", queries, len(b.result.items))
				}
				_, immediate := view.Access("タグ検索 indexed-sm100")
				if immediate != (overlap != 0) {
					t.Fatal("warm public tags were not immediately available where expected")
				}
				wantBatches := []int{24}
				if overlap < 24 {
					wantBatches = append(wantBatches, 24-overlap)
					if b.result.items[overlap].tagsKnown {
						t.Fatal("unresolved row was treated as already known")
					}
					time.Sleep(latency)
					pump()
				}
				if !slices.Equal(batches, wantBatches) {
					t.Fatalf("public index batches %v, want %v", batches, wantBatches)
				}
				for i, item := range b.result.items {
					if !item.tagsKnown || len(item.tags) != 3 {
						t.Fatalf("row %d has incomplete tags", i)
					}
				}
				if overlap != 0 && &b.nativeVisits[1].page.items[0].tags[0] != &b.result.items[0].tags[0] {
					t.Fatal("catalog history retained a second copy of the cached tags")
				}
				t.Logf("primary=%d public batch IDs=%v all tags=%v retained payload=%d B across %d entries",
					len(queries), batches, time.Since(secondStart), b.searchTagCache.bytes, len(b.searchTagCache.entries))
				clickTagBackFixture(t, view, "戻る", pump)
				if !slices.Equal(batches, wantBatches) || len(queries) != 2 {
					t.Fatal("Back repeated a completed lookup")
				}
			})
		})
	}
}

func TestSignedInSearchDiscardsLatePublicTagsOnLoginChange(t *testing.T) {
	headlessSynctest(t, func(t *testing.T) {
		const latency = 40 * time.Millisecond
		batches := 0
		b, view, pump := newTagBackFixture(t, func(req *http.Request) (*http.Response, error) {
			batches++
			time.Sleep(latency)
			return testResponse(200, fmt.Sprintf(`{"meta":{"status":200},"data":[{"contentId":"sm1","tags":"public-%d"}]}`, batches)), nil
		})
		b.catalog.session = func(string) (*http.Cookie, error) {
			return &http.Cookie{Name: "user_session", Value: "synthetic", Secure: true}, nil
		}
		clickTagBackFixture(t, view, "検索", pump)
		if b.result.searchMode != signedInSearchMode || batches != 1 {
			t.Fatal("fixture did not start a signed-in public lookup")
		}
		b.trackOfficialLogin(&b.officialLogin, accountSettings)
		time.Sleep(latency)
		pump()
		if b.result.items[0].tagsKnown || len(b.searchTagCache.entries) != 0 {
			t.Fatal("a response from before the authentication change was applied or retained")
		}
		b.searchInput.field = "different"
		clickTagBackFixture(t, view, "検索", pump)
		if batches != 2 || b.result.items[0].tagsKnown {
			t.Fatal("fresh search did not send the missing ID again")
		}
		time.Sleep(latency)
		pump()
		if !slices.Equal(b.result.items[0].tags, []string{"public-2"}) || len(b.searchTagCache.entries) != 1 {
			t.Fatal("fresh public tags were not retained")
		}
		if !b.requireLogin(b.loginEvidence.issue()) || len(b.searchTagCache.entries) != 0 || b.searchTagCache.bytes != 0 {
			t.Fatal("confirmed session loss retained the shared tags")
		}
	})
}

func TestSearchTagCachePreservesLiveTagsAndBoundsRetention(t *testing.T) {
	now := time.Now()
	var cache searchTagCache
	before, after := catalogPage{}, catalogPage{}
	for i := 1; i <= searchTagCacheEntries+1; i++ {
		item := card{link: fmt.Sprintf("%swatch/sm%d", home, i)}
		before.items = append(before.items, item)
		item.tags, item.tagsKnown = []string{"public"}, true
		after.items = append(after.items, item)
	}
	cache.remember(before, after, now)
	if cache.tagsFor("sm1") != nil || len(cache.entries) != searchTagCacheEntries || cache.bytes > searchTagCacheBytes {
		t.Fatal("entry count did not evict the oldest tag set")
	}

	page := catalogPage{items: []card{
		{link: home + "watch/sm2", tags: []string{"live"}, tagsKnown: true},
		{link: home + "watch/sm3", tagsKnown: true},
		{link: home + "watch/sm4", masked: true},
		{link: home + "watch/sm5"},
	}}
	res := cache.apply(page, now)
	if !slices.Equal(res.items[0].tags, []string{"live"}) || !res.items[1].tagsKnown || len(res.items[1].tags) != 0 ||
		res.items[2].tagsKnown || !slices.Equal(res.items[3].tags, []string{"public"}) || !res.hasSnapshotTags {
		t.Fatalf("cache replaced authoritative or masked row: %+v", res)
	}
	if cache.apply(page, now.Add(searchTagCacheLifetime)).hasSnapshotTags || len(cache.entries) != 0 || cache.bytes != 0 {
		t.Fatal("expired entries survived a lookup at their deadline")
	}

	for i := range after.items {
		after.items[i].tags = []string{strings.Repeat("a", 1_000), strings.Repeat("b", 1_000)}
	}
	cache.remember(before, after, now)
	if len(cache.entries) == 0 || len(cache.entries) >= searchTagCacheEntries || cache.bytes > searchTagCacheBytes {
		t.Fatal("the byte cap did not bound large responses")
	}
}
