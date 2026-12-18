package main

import (
	"fmt"
	"net/http"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sh4869221b/niconico-mygo-shared/mygo"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

// Use the actual browser navigation and loading code, dispatching its UI
// callbacks to the headless test thread. Requests are fixture-only.
func newTagBackFixture(t *testing.T, lookup func(*http.Request) (*http.Response, error)) (*browser, *ui.Tester, func()) {
	t.Helper()
	queue := make(chan func(), 8)
	b := &browser{
		win: new(mygo.Window), navigation: []screenRoute{routeFor(home)}, closeHelpAcknowledged: true,
		catalog: newCatalog(nil), dispatchCatalog: func(fn func()) { queue <- fn },
	}
	b.catalog.http.Transport = requestFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Host {
		case apiHost:
			var rows []string
			for i := 1; i <= 32; i++ {
				rows = append(rows, fmt.Sprintf(`{"id":"sm%d","title":"作品 %02d"}`, i, i))
			}
			return testResponse(200, `{"meta":{"status":200},"data":{"items":[`+strings.Join(rows, ",")+`]}}`), nil
		case "ext.nicovideo.jp":
			id := strings.TrimPrefix(req.URL.Path, "/api/getthumbinfo/")
			return testResponse(200, `<r status="ok"><thumb><video_id>`+id+`</video_id><title>詳細 `+id+`</title></thumb></r>`), nil
		case snapshotHost:
			return lookup(req)
		default:
			return nil, fmt.Errorf("unexpected fixture request: %v", req.URL)
		}
	})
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
	b.searchInput.field = "fixture"
	return b, view, pump
}

func clickTagBackFixture(t *testing.T, v *ui.Tester, label string, pump func()) {
	t.Helper()
	if err := v.Click(label); err != nil {
		t.Fatal(err)
	}
	pump()
}

func tagBackSynctest(t *testing.T, test func(*testing.T)) {
	t.Helper()
	// MyGo's raster workers are process-wide. Do not start persistent helpers
	// inside the isolated clock used by these tests.
	previous := runtime.GOMAXPROCS(1)
	defer runtime.GOMAXPROCS(previous)
	synctest.Test(t, test)
}

func TestCachedTagLookupRestartsAfterBack(t *testing.T) {
	for _, tc := range []struct {
		name         string
		stayOnSearch bool
	}{{"already back", true}, {"left again", false}} {
		t.Run(tc.name, func(t *testing.T) {
			tagBackSynctest(t, func(t *testing.T) {
				calls := 0
				firstCanceled := false
				releaseLate := make(chan struct{})
				secondRelease := make(chan struct{})
				b, v, pump := newTagBackFixture(t, func(req *http.Request) (*http.Response, error) {
					calls++
					if calls == 1 {
						<-req.Context().Done()
						firstCanceled = true
						<-releaseLate
						// Simulate a transport that delivers a late answer despite cancellation.
						return testResponse(200, `{"meta":{"status":200},"data":[{"contentId":"sm20","tags":"古い応答"}]}`), nil
					}
					<-secondRelease
					return testResponse(200, `{"meta":{"status":200},"data":[{"contentId":"sm20","tags":"再開のタグ"}]}`), nil
				})
				defer func() {
					// Ensure neither fixture can block cleanup after an assertion failure.
					select {
					case <-releaseLate:
					default:
						close(releaseLate)
					}
					select {
					case <-secondRelease:
					default:
						close(secondRelease)
					}
					b.cancelLoad()
					pump()
				}()
				clickTagBackFixture(t, v, "検索", pump)
				visit := b.nativeVisit()
				ranking := slices.Clone(b.result.items)
				visit.list.ScrollTo(19, ui.Start)
				v.Frame()
				clickTagBackFixture(t, v, "作品 20", pump)
				history := slices.Clone(b.navigation)
				if !firstCanceled || b.current() != home+"watch/sm20" || b.result.title != "詳細 sm20" {
					t.Fatalf("search was not interrupted by opening the video: %v %v", firstCanceled, b.result)
				}
				clickTagBackFixture(t, v, "戻る", pump)
				if b.nativeVisit() != visit || calls != 1 || !v.Focused("作品 20") {
					t.Fatalf("Back did not restore cached focus while the old request exited: calls=%d, focus=%v", calls, v.Focused("作品 20"))
				}
				if tc.stayOnSearch {
					// The delayed cancellation finishes after Back. Resume automatically.
					close(releaseLate)
					pump()
				} else {
					// A late reply must not modify the detail screen or retry offscreen.
					clickTagBackFixture(t, v, "進む", pump)
					close(releaseLate)
					pump()
					if b.result.title != "詳細 sm20" || b.result.hasSnapshotTags || calls != 1 {
						t.Fatalf("late completion changed the detail or retried offscreen: %+v", b.result)
					}
					clickTagBackFixture(t, v, "戻る", pump)
				}
				firstBefore, _ := visit.list.Visible()
				if calls != 2 || !v.Focused("作品 20") || firstBefore < 10 {
					t.Fatalf("Back failed to resume in-place: calls=%d first=%d focus=%v", calls, firstBefore, v.Focused("作品 20"))
				}
				close(secondRelease)
				pump()
				firstAfter, _ := visit.list.Visible()
				if firstAfter != firstBefore || !v.Focused("作品 20") || !slices.Equal(b.navigation, history) ||
					!slices.EqualFunc(ranking, b.result.items, func(a, d card) bool { return a.link == d.link }) {
					t.Fatalf("lookup changed scroll, focus, history, or order: first=%d to %d, focus=%v", firstBefore, firstAfter, v.Focused("作品 20"))
				}
				if _, ok := v.Access("タグ検索 再開のタグ"); !ok || v.HasText("古い応答") {
					t.Fatal(v.Texts())
				}
				for range 3 {
					clickTagBackFixture(t, v, "進む", pump)
					clickTagBackFixture(t, v, "戻る", pump)
				}
				if calls != 2 {
					t.Fatalf("cached page made %d requests after repeated Back/Forward", calls)
				}
			})
		})
	}
}

func TestCachedTagLookupDoesNotRetryTerminalResults(t *testing.T) {
	for _, outcome := range []string{"timeout", "HTTP 503", "empty"} {
		t.Run(outcome, func(t *testing.T) {
			tagBackSynctest(t, func(t *testing.T) {
				calls := 0
				b, v, pump := newTagBackFixture(t, func(req *http.Request) (*http.Response, error) {
					calls++
					switch outcome {
					case "timeout":
						<-req.Context().Done()
						return nil, req.Context().Err()
					case "HTTP 503":
						return testResponse(503, ""), nil
					default:
						return testResponse(200, `{"meta":{"status":200},"data":[]}`), nil
					}
				})
				clickTagBackFixture(t, v, "検索", pump)
				if outcome == "timeout" {
					time.Sleep(snapshotTagTimeout + time.Millisecond)
					pump()
				}
				if b.nativeVisit().searchTags != nil {
					t.Fatal("terminal result left a pending lookup")
				}
				clickTagBackFixture(t, v, "作品 01", pump)
				clickTagBackFixture(t, v, "戻る", pump)
				if calls != 1 || b.result.hasSnapshotTags {
					t.Fatalf("%s unexpectedly retried or changed tags: calls=%d", outcome, calls)
				}
			})
		})
	}
}

func TestCachedTagLookupDoesNotRetrySecondDeparture(t *testing.T) {
	tagBackSynctest(t, func(t *testing.T) {
		calls := 0
		b, v, pump := newTagBackFixture(t, func(req *http.Request) (*http.Response, error) {
			calls++
			<-req.Context().Done()
			return nil, req.Context().Err()
		})
		defer func() { b.cancelLoad(); pump() }()
		clickTagBackFixture(t, v, "検索", pump)
		clickTagBackFixture(t, v, "作品 01", pump)
		clickTagBackFixture(t, v, "戻る", pump)
		if calls != 2 {
			t.Fatalf("first Back did not resume: calls=%d", calls)
		}
		for range 3 {
			clickTagBackFixture(t, v, "進む", pump)
			clickTagBackFixture(t, v, "戻る", pump)
		}
		if calls != 2 {
			t.Fatalf("a second interruption allowed a third request: calls=%d", calls)
		}
	})
}
