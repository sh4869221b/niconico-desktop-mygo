package main

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

func TestCollectionRefilterAndSearchTagsSurviveHistoryNavigation(t *testing.T) {
	headlessSynctest(t, func(t *testing.T) {
		b, view, pump := newTagBackFixture(t, nil)
		b.catalog.session = func(string) (*http.Cookie, error) {
			return &http.Cookie{Name: "user_session", Value: "synthetic", Secure: true}, nil
		}
		var primary, batches, scans, collectionBatches int
		b.catalog.http.Transport = requestFunc(func(req *http.Request) (*http.Response, error) {
			switch {
			case req.URL.Host == snapshotHost:
				if req.URL.Query().Get("fields") == "contentId,tags,startTime" {
					collectionBatches++
					var rows []string
					for i := range 6 {
						id := req.URL.Query().Get(fmt.Sprintf("filters[contentId][%d]", i))
						rows = append(rows, fmt.Sprintf(`{"contentId":%q,"tags":"collection-fixture","startTime":"2026-11-29T20:10:00+09:00"}`, id))
					}
					return testResponse(200, `{"meta":{"status":200},"data":[`+strings.Join(rows, ",")+`]}`), nil
				}
				batches++
				return testResponse(200, `{"meta":{"status":200},"data":[{"contentId":"sm100","tags":"shared-fixture"}]}`), nil
			case strings.HasPrefix(req.URL.Path, "/v2/mylists/"):
				scans++
				return publicRefilterResponse(req.URL.Query().Get("page"), false), nil
			case req.URL.Host == apiHost:
				primary++
				return testResponse(200, `{"meta":{"status":200},"data":{"items":[{"id":"sm100","title":"Fixture"}]}}`), nil
			default:
				return nil, fmt.Errorf("unexpected fixture request")
			}
		})
		clickTagBackFixture(t, view, "検索", pump)
		if b.result.searchMode != signedInSearchMode || batches != 1 || !b.result.items[0].tagsKnown {
			t.Fatal("initial history search did not populate public tags")
		}
		r := routeFor(home + "mylist/100")
		r.collectionQuery = "red"
		b.openNative(r, true)
		pump()
		if scans != 3 || collectionBatches != 1 || len(b.result.items) != 6 || !b.result.hasSnapshotTags {
			t.Fatalf("collection did not complete its three pages: scans=%d error=%v", scans, b.resultErr)
		}
		clickTagBackFixture(t, view, "一覧全体の動画タイトル", pump)
		view.Key(ui.Ctrl, ui.KeyA)
		view.Type("red one")
		clickTagBackFixture(t, view, "絞り込む", pump)
		if scans != 3 || collectionBatches != 1 || !b.result.collectionRefiltered || len(b.result.items) != 3 || !b.result.items[0].tagsKnown {
			t.Fatal("collection narrowing did not reuse the scan")
		}
		clickTagBackFixture(t, view, "戻る", pump)
		clickTagBackFixture(t, view, "戻る", pump)
		if b.result.searchMode != signedInSearchMode || !b.result.items[0].tagsKnown || batches != 1 || primary != 1 {
			t.Fatal("visiting a collection disturbed tag restoration in search history")
		}
		clickTagBackFixture(t, view, "進む", pump)
		clickTagBackFixture(t, view, "進む", pump)
		if scans != 3 || len(b.result.items) != 3 || batches != 1 || collectionBatches != 1 {
			t.Fatal("forward navigation fetched an already restored collection or search tags")
		}
		b.searchInput.field = "next fixture"
		clickTagBackFixture(t, view, "検索", pump)
		if primary != 2 || scans != 3 || batches != 1 || !b.result.items[0].tagsKnown {
			t.Fatal("a later search did not reuse the same public tags")
		}
	})
}

func TestPublicCollectionNarrowingReusesOnlyTheCurrentCompleteScan(t *testing.T) {
	headlessSynctest(t, func(t *testing.T) {
		const latency = 20 * time.Millisecond
		var pages []string
		isPublic := true
		c := newCatalog(nil)
		c.http.Transport = requestFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Path != "/v2/mylists/100" || req.Header.Get("Cookie") != "" {
				return nil, fmt.Errorf("unexpected list request")
			}
			page := req.URL.Query().Get("page")
			pages = append(pages, page)
			time.Sleep(latency)
			if !isPublic {
				return testResponse(403, ""), nil
			}
			return publicRefilterResponse(page, false), nil
		})
		queue := make(chan func(), 8)
		route := routeFor(home + "mylist/100")
		b := &browser{navigation: []screenRoute{route}, catalog: c, closeHelpAcknowledged: true,
			dispatchCatalog: func(fn func()) { queue <- fn }}
		view := ui.NewTester(b.draw, 1260, 850)
		pump := func() {
			for {
				synctest.Wait()
				select {
				case fn := <-queue:
					fn()
				default:
					view.Frame()
					return
				}
			}
		}
		submit := func(term string) {
			t.Helper()
			clickTagBackFixture(t, view, "一覧全体の動画タイトル", pump)
			view.Key(ui.Ctrl, ui.KeyA)
			view.Type(term)
			clickTagBackFixture(t, view, "絞り込む", pump)
		}
		clickTagBackFixture(t, view, "一覧全体を絞り込む", pump)
		submit("red")
		time.Sleep(3 * latency)
		pump()
		if !slices.Equal(pages, []string{"1", "2", "3"}) || len(b.result.items) != 6 {
			t.Fatalf("first full scan = %v, items=%d, error=%v", pages, len(b.result.items), b.resultErr)
		}
		at := b.result.collectionScanAt
		now := time.Now()
		submit(" RED ONE ")
		if b.busy || !b.result.collectionRefiltered || b.result.collectionScanAt != at ||
			!slices.Equal(pages, []string{"1", "2", "3"}) || len(b.result.items) != 3 || time.Since(now) != 0 ||
			!view.HasText("直前に取得した公開一覧から絞り込みました") {
			t.Fatalf("narrowing did not reuse and label the complete result: %v, items=%d", pages, len(b.result.items))
		}
		for i, row := range b.result.items {
			if row.link != fmt.Sprintf("%swatch/sm%d00", home, i+1) || row.title != "red one" {
				t.Fatalf("narrowed row order or identity changed: %+v", row)
			}
		}
		submit("red one again")
		if b.result.collectionScanAt != at || len(b.result.items) != 0 || len(pages) != 3 {
			t.Fatal("repeated narrowing refreshed the scan age or lost empty-result semantics")
		}
		submit("red one")
		time.Sleep(3 * latency)
		pump()
		if len(pages) != 6 || len(b.result.items) != 3 || b.result.collectionRefiltered {
			t.Fatal("widening did not refresh all three pages")
		}
		time.Sleep(collectionRefilterTTL)
		submit("red one again")
		time.Sleep(3 * latency)
		pump()
		if len(pages) != 9 || b.result.collectionRefiltered {
			t.Fatal("expired result was reused")
		}
		isPublic = false
		clickTagBackFixture(t, view, "更新", pump)
		time.Sleep(latency)
		pump()
		if len(pages) != 10 || b.resultErr == nil || len(b.result.items) != 0 {
			t.Fatal("refresh hid an access error behind cached results")
		}
		clickTagBackFixture(t, view, "戻る", pump)
		time.Sleep(latency)
		pump()
		if len(pages) != 11 || b.resultErr == nil || len(b.result.items) != 0 {
			t.Fatal("Back revived a cached result after an access error")
		}
	})
}

func TestPublicCollectionDuplicateAndPrivateScansAreNeverReused(t *testing.T) {
	for _, tc := range []struct {
		target    string
		duplicate bool
	}{
		{target: home + "mylist/100", duplicate: true},
		{target: mylists + "#/100"},
	} {
		t.Run(tc.target, func(t *testing.T) {
			c := newCatalog(func(string) (*http.Cookie, error) {
				return &http.Cookie{Name: "user_session", Value: "fixture", Secure: true}, nil
			})
			c.http.Transport = requestFunc(func(req *http.Request) (*http.Response, error) {
				return publicRefilterResponse(req.URL.Query().Get("page"), tc.duplicate), nil
			})
			r := routeFor(tc.target)
			r.collectionQuery = "red"
			p, err := c.load(t.Context(), r)
			if err != nil || len(p.items) != 6 || !p.collectionScanAt.IsZero() {
				t.Fatalf("scan did not preserve its response without marking it reusable: %v, items=%d", err, len(p.items))
			}
		})
	}
}

func TestPublicCollectionRefilterDistinguishesCompleteEmptyAndInterruptedScans(t *testing.T) {
	for _, status := range []string{"complete empty", "incomplete", "canceled"} {
		t.Run(status, func(t *testing.T) {
			headlessSynctest(t, func(t *testing.T) {
				var requests atomic.Int32
				c := newCatalog(nil)
				c.http.Transport = requestFunc(func(req *http.Request) (*http.Response, error) {
					number := requests.Add(1)
					page := req.URL.Query().Get("page")
					if status == "incomplete" && number == 3 {
						return collectionResponse(map[string]any{"mylist": map[string]any{
							"totalItemCount": 12, "hasNext": false, "items": []any{},
						}}), nil
					}
					if status == "canceled" && number == 2 {
						<-req.Context().Done()
						return nil, req.Context().Err()
					}
					return publicRefilterResponse(page, false), nil
				})
				queue := make(chan func(), 8)
				route := routeFor(home + "mylist/100")
				route.collectionQuery = "no match"
				b := &browser{index: -1, catalog: c, dispatchCatalog: func(fn func()) { queue <- fn }}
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
				b.openNative(route, true)
				pump()
				when := b.result.collectionScanAt
				if status == "complete empty" {
					if requests.Load() != 3 || b.resultErr != nil || when.IsZero() || len(b.result.items) != 0 || b.nativeVisit().hasPage {
						t.Fatal("a verified empty scan should have a timestamp without a saved display page")
					}
					time.Sleep(collectionRefilterTTL / 2)
				} else if !when.IsZero() {
					t.Fatal("a canceled or incomplete scan carried a timestamp")
				}
				before := requests.Load()
				route.collectionQuery += " tighter"
				b.openNative(route, true)
				pump()
				if status != "complete empty" {
					if requests.Load() != before+3 || b.resultErr != nil || b.result.collectionRefiltered {
						t.Fatal("narrowing after an unsuccessful scan failed to fetch all pages")
					}
					return
				}
				if requests.Load() != before || b.result.collectionScanAt != when || !b.result.collectionRefiltered {
					t.Fatal("narrowing a verified empty result did not reuse its original scan")
				}
				time.Sleep(collectionRefilterTTL/2 - time.Microsecond)
				route.collectionQuery += " still tighter"
				b.openNative(route, true)
				pump()
				if requests.Load() != before || b.result.collectionScanAt != when || !b.result.collectionRefiltered {
					t.Fatal("second narrowing did not retain the original scan timestamp")
				}
				time.Sleep(time.Microsecond)
				route.collectionQuery += " at expiry"
				b.openNative(route, true)
				pump()
				if requests.Load() != before+3 || b.result.collectionRefiltered {
					t.Fatal("repeated narrowing extended the life of the original scan")
				}
			})
		})
	}
}

func publicRefilterResponse(page string, duplicate bool) *http.Response {
	var rows []map[string]any
	for i, title := range []string{"red one", "red two", "blue"} {
		id := fmt.Sprintf("sm%s0%d", page, i)
		if duplicate && page == "3" {
			id = fmt.Sprintf("sm10%d", i)
		}
		rows = append(rows, map[string]any{"video": map[string]any{"id": id, "title": title}})
	}
	// Masked rows can participate in pagination but never in the result.
	rows = append(rows, map[string]any{"video": map[string]any{
		"id": fmt.Sprintf("sm%s04", page), "title": "red one hidden", "requireSensitiveMasking": true,
	}})
	return collectionResponse(map[string]any{"mylist": map[string]any{
		"totalItemCount": 12, "hasNext": page != "3", "items": rows,
	}})
}
