package main

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestSearchTagBatchForAuthenticatedAndGuestResults(t *testing.T) {
	for _, auth := range []bool{false, true} {
		for _, button := range []string{"検索", "タグ検索"} {
			t.Run(button+map[bool]string{true: "/authenticated", false: "/guest"}[auth], func(t *testing.T) {
				tagBackSynctest(t, func(t *testing.T) {
					batches, primary, sessionReads := 0, 0, 0
					const term = "レッツゴー！陰陽師"
					expectedTags := []string{"陰陽師", "レッツゴー！陰陽師", "公式", "音楽", "ゲーム", "3月6日投稿動画", "新・豪血寺一族", "ぷよぷよ禁止令", "重要ニコニコ文化財", "全てはここから始まった", "矢部野ピコ麻呂"}
					release := make(chan struct{})
					b, v, pump := newTagBackFixture(t, func(req *http.Request) (*http.Response, error) {
						batches++
						if req.Header.Get("Cookie") != "" || req.Header.Get("X-Frontend-Id") != "" {
							t.Fatal("credentials/frontend headers reached public index")
						}
						q := req.URL.Query()
						if q.Get("q") != "" || q.Has("targets") || q.Get("_limit") != "2" || q.Get("filters[contentId][0]") != "sm9" || q.Get("filters[contentId][1]") != "so13" {
							t.Fatal("query/order/masked/known-empty eligibility changed")
						}
						select {
						case <-release:
						case <-req.Context().Done():
							return nil, req.Context().Err()
						}
						return testResponse(200, `{"meta":{"status":200},"data":[{"contentId":"sm9","tags":"`+strings.Join(expectedTags, " ")+`"},{"contentId":"sm12","tags":"masked must not apply"}]}`), nil
					})
					if auth {
						b.catalog.session = func(target string) (*http.Cookie, error) {
							sessionReads++
							if !strings.HasPrefix(target, "https://"+apiHost+accountSearchPath) {
								t.Fatal("session scope expanded")
							}
							return &http.Cookie{Name: "user_session", Value: "synthetic-test-only", Secure: true}, nil
						}
					}
					b.searchInput.field = term
					prior := b.catalog.http.Transport
					b.catalog.http.Transport = requestFunc(func(req *http.Request) (*http.Response, error) {
						if req.URL.Host == "ext.nicovideo.jp" && req.URL.Path == "/api/getthumbinfo/sm9" {
							if req.Header.Get("Cookie") != "" {
								t.Fatal("cookie reached public details")
							}
							return testResponse(200, `<r status="ok"><thumb><video_id>sm9</video_id><title>detail</title><tags domain="jp"><tag>`+strings.Join(expectedTags, "</tag><tag>")+`</tag></tags></thumb></r>`), nil
						}
						if req.URL.Host != apiHost {
							return prior.RoundTrip(req)
						}
						primary++
						if (req.Header.Get("Cookie") != "") != auth || req.Header.Get("X-Frontend-Id") != "6" {
							t.Fatal("primary authentication changed")
						}
						key := "keyword"
						if button == "タグ検索" {
							key = "tag"
						}
						if req.URL.Query().Get(key) != term {
							t.Fatal("search mode/term changed")
						}
						return testResponse(200, `{"meta":{"status":200},"data":{"totalCount":64,"hasNext":true,"items":[{"id":"sm9","title":"first"},{"id":"sm10","title":"known empty","tags":[]},{"id":"sm12","title":"masked","requireSensitiveMasking":true},{"id":"so13","title":"account-visible but absent from public index"}]}}`), nil
					})
					clickTagBackFixture(t, v, button, pump)
					if len(b.result.items) != 4 || b.result.items[0].tagsKnown {
						t.Fatal("primary result blocked or missing tags treated as empty")
					}
					close(release)
					pump()
					wantMode := publicSearchMode
					if auth {
						wantMode = "ログイン検索"
					}
					if b.result.searchMode != wantMode || primary != 1 || batches != 1 || sessionReads != map[bool]int{true: 1, false: 0}[auth] {
						t.Fatalf("mode=%s primary=%d batch=%d sessionReads=%d", b.result.searchMode, primary, batches, sessionReads)
					}
					if _, ok := v.AccessNamed("タグ検索 陰陽師"); !ok {
						t.Fatal("public tags missing from original result")
					}
					if !slices.Equal(b.result.items[0].tags, expectedTags) {
						t.Fatal("sm9 listing did not preserve all 11 public tags")
					}
					rows := b.result.items
					if !rows[1].tagsKnown || len(rows[1].tags) != 0 || rows[2].tagsKnown || !rows[2].masked || rows[3].tagsKnown || rows[3].link != home+"watch/so13" || !b.result.more || *b.result.total != 64 {
						t.Fatal("known-empty/mask/limited row/visibility/order/count changed")
					}
					clickTagBackFixture(t, v, "first", pump)
					if !slices.Equal(b.result.tags, expectedTags) {
						t.Fatal("sm9 listing/detail tags differ")
					}
					clickTagBackFixture(t, v, "戻る", pump)
					if batches != 1 || primary != 1 || b.result.searchMode != wantMode {
						t.Fatal("cached visit retried or replaced authenticated result")
					}
				})
			})
		}
	}
}

func TestAuthenticatedMissingTagsAndBatchTimeoutStayUnknown(t *testing.T) {
	for _, button := range []string{"検索", "タグ検索"} {
		t.Run(button, func(t *testing.T) {
			tagBackSynctest(t, func(t *testing.T) {
				batches := 0
				b, v, pump := newTagBackFixture(t, func(req *http.Request) (*http.Response, error) {
					batches++
					if req.Header.Get("Cookie") != "" {
						t.Fatal("cookie reached public index")
					}
					<-req.Context().Done()
					return nil, req.Context().Err()
				})
				b.catalog.session = func(string) (*http.Cookie, error) {
					return &http.Cookie{Name: "user_session", Value: "synthetic-test-only", Secure: true}, nil
				}
				clickTagBackFixture(t, v, button, pump)
				if len(b.result.items) != 32 || b.result.items[0].tagsKnown {
					t.Fatal("initial render blocked or missing classified empty")
				}
				time.Sleep(snapshotTagTimeout + time.Millisecond)
				pump()
				if batches != 1 || b.result.items[0].tagsKnown || !v.HasText("タグ未取得（タイトルで詳細を開く）") || v.HasText("タグはありません。") {
					t.Fatal("timeout invented tags/empty or retried")
				}
			})
		})
	}
}
