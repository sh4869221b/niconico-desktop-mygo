package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

func TestCollectionTitleFilterSearchesPastTheFirstPageInDefaultOrder(t *testing.T) {
	for _, target := range []string{home + "user/123/video", home + "mylist/123", mylists + "#/123"} {
		t.Run(target, func(t *testing.T) {
			r := routeFor(target)
			r.collectionQuery = "NEKO"
			var pages []string
			client := catalog{
				http: &http.Client{Transport: requestFunc(func(req *http.Request) (*http.Response, error) {
					q := req.URL.Query()
					pages = append(pages, q.Get("page"))
					if q.Get("q") != "" || q.Get("sortKey") != "" && r.kind != screenUser {
						t.Fatalf("request changed the existing list order or sent the local query: %v", q)
					}
					rows := []map[string]any{}
					for _, item := range []struct{ id, title string }{{"sm12", "neko 最初"}, {"sm4", "nEko 次"}} {
						if q.Get("page") == "2" {
							rows = append(rows, map[string]any{"video": map[string]any{"id": item.id, "title": item.title}, "essential": map[string]any{"id": item.id, "title": item.title}})
						}
					}
					if q.Get("page") == "1" {
						video := map[string]any{"id": "sm9", "title": "対象外"}
						rows = append(rows, map[string]any{"video": video, "essential": video})
					}
					result := map[string]any{"items": rows, "hasNext": q.Get("page") == "1"}
					if r.kind == screenUser {
						result["totalCount"] = 3
					} else {
						result["totalItemCount"] = 3
						result = map[string]any{"mylist": result}
					}
					return collectionResponse(result), nil
				})},
				session: func(string) (*http.Cookie, error) {
					return &http.Cookie{Name: "user_session", Value: "fixture", Secure: true}, nil
				},
			}
			p, err := client.load(t.Context(), r)
			if err != nil || !slices.Equal(pages, []string{"1", "2"}) || p.more || len(p.items) != 2 || p.items[0].link != home+"watch/sm12" || p.items[1].link != home+"watch/sm4" {
				t.Fatalf("whole-list filtering did not preserve the ordered matches: %v %+v (%v)", pages, p.items, err)
			}
		})
	}
}

func TestCollectionFilterWithIncompleteResponseReturnsNoPartialResults(t *testing.T) {
	for _, metadata := range []map[string]any{{}, {"hasNext": false, "totalItemCount": 20}} {
		metadata["items"] = []map[string]any{{"video": map[string]any{"id": "sm1", "title": "neko"}}}
		client := catalog{http: &http.Client{Transport: requestFunc(func(*http.Request) (*http.Response, error) {
			return collectionResponse(map[string]any{"mylist": metadata}), nil
		})}}
		r := routeFor(home + "mylist/123")
		r.collectionQuery = "neko"
		p, err := client.load(t.Context(), r)
		if !errors.Is(err, errIncompleteCollection) || len(p.items) != 0 {
			t.Fatalf("partial collection appeared complete: %+v (%v)", p.items, err)
		}
	}
}

func TestCollectionFilterDetectsCanonicalOverlapOnlyInCreatorVideos(t *testing.T) {
	type fixtureVideo struct {
		id, title string
		masked    bool
	}
	first := fixtureVideo{id: "sm1", title: "target"}
	last := fixtureVideo{id: "sm3", title: "target"}
	overlap := [2][]fixtureVideo{
		{first, {id: "sm2", title: "outside the filter"}},
		{{id: "SM2", title: "outside the filter"}, last},
	}
	masked := fixtureVideo{id: "sm4", title: "target", masked: true}
	alias := fixtureVideo{id: "123456", title: "outside the filter"}
	for _, tt := range []struct {
		name, target string
		pages        [2][]fixtureVideo
		incomplete   bool
	}{
		{name: "creator overlap despite matching raw total", target: home + "user/123/video", pages: overlap, incomplete: true},
		{name: "creator placeholders", target: home + "user/123/video", pages: [2][]fixtureVideo{
			{first, {}, masked, alias}, {{}, masked, alias, last},
		}},
		{name: "public mylist", target: home + "mylist/123", pages: overlap},
		{name: "own mylist", target: mylists + "#/123", pages: overlap},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := routeFor(tt.target)
			r.collectionQuery = "target"
			var requested []string
			client := catalog{
				http: &http.Client{Transport: requestFunc(func(req *http.Request) (*http.Response, error) {
					page := req.URL.Query().Get("page")
					requested = append(requested, page)
					index := len(requested) - 1
					if index >= len(tt.pages) {
						t.Fatal("scan read beyond the fixture's last page")
					}
					rows := make([]map[string]any, 0, len(tt.pages[index]))
					for _, row := range tt.pages[index] {
						v := map[string]any{"id": row.id, "title": row.title, "requireSensitiveMasking": row.masked}
						rows = append(rows, map[string]any{"essential": v, "video": v})
					}
					total := len(tt.pages[0]) + len(tt.pages[1])
					data := map[string]any{"items": rows, "hasNext": index == 0}
					if r.kind == screenUser {
						data["totalCount"] = total
					} else {
						data["totalItemCount"] = total
						data = map[string]any{"mylist": data}
					}
					return collectionResponse(data), nil
				})},
				session: func(string) (*http.Cookie, error) {
					return &http.Cookie{Name: "user_session", Value: "fixture", Secure: true}, nil
				},
			}
			p, err := client.load(t.Context(), r)
			if !slices.Equal(requested, []string{"1", "2"}) {
				t.Fatalf("requested pages %v, want both pages in order", requested)
			}
			if tt.incomplete {
				if !errors.Is(err, errIncompleteCollection) || len(p.items) != 0 {
					t.Fatalf("overlapping creator pages appeared complete: %d results, error %v", len(p.items), err)
				}
			} else if err != nil || len(p.items) != 2 || p.items[0].link != home+"watch/sm1" || p.items[1].link != home+"watch/sm3" {
				t.Fatalf("expected the two visible matches in original order: %+v (%v)", p.items, err)
			}
		})
	}
}

func TestCollectionFilterClassifiesFailuresWithoutExposingRequestData(t *testing.T) {
	const privateDetail = "fixture-private-detail"
	for _, tt := range []struct {
		name        string
		status      int
		response    string
		transport   error
		read        error
		want        error
		rateLimited bool
	}{
		{name: "HTTP limit", status: http.StatusTooManyRequests, response: privateDetail,
			want: catalogHTTPStatus(http.StatusTooManyRequests), rateLimited: true},
		{name: "API limit", status: http.StatusOK, response: `{"meta":{"status":429,"message":"` + privateDetail + `"},"data":"` + privateDetail + `"}`,
			want: catalogListAPIStatus(http.StatusTooManyRequests), rateLimited: true},
		{name: "API failure", status: http.StatusOK, response: `{"meta":{"status":503,"message":"` + privateDetail + `"}}`,
			want: catalogListAPIStatus(http.StatusServiceUnavailable)},
		{name: "malformed JSON", status: http.StatusOK, response: `{"raw":` + privateDetail, want: listEnvelopeSyntax},
		{name: "wrong outer type", status: http.StatusOK, response: `{"meta":"` + privateDetail + `"}`, want: listEnvelopeShape},
		{name: "missing success data", status: http.StatusOK, response: `{"meta":{"status":200},"data":null}`, want: listDataMissing},
		{name: "missing status", status: http.StatusOK, response: `{"error":"` + privateDetail + `"}`, want: listEnvelopeStatus},
		{name: "timeout", transport: &url.Error{URL: "https://example.invalid/" + privateDetail, Err: context.DeadlineExceeded},
			want: catalogHeaderTimeout},
		{name: "response timeout", status: http.StatusOK, read: context.DeadlineExceeded, want: catalogBodyTimeout},
		{name: "network failure", transport: errors.New(privateDetail), want: errCatalogNetwork},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var pages []string
			client := catalog{http: &http.Client{Transport: requestFunc(func(req *http.Request) (*http.Response, error) {
				page := req.URL.Query().Get("page")
				pages = append(pages, page)
				if req.URL.Query().Get("q") != "" {
					t.Fatal("the local title was sent to the API")
				}
				if page == "1" {
					return collectionResponse(map[string]any{"hasNext": true, "items": []map[string]any{
						{"essential": map[string]any{"id": "sm1", "title": privateDetail}},
					}}), nil
				}
				if tt.transport != nil {
					return nil, tt.transport
				}
				var body io.Reader = strings.NewReader(tt.response)
				if tt.read != nil {
					body = iotest.ErrReader(tt.read)
				}
				return &http.Response{StatusCode: tt.status, Body: io.NopCloser(body),
					Header: http.Header{"Retry-After": {"120"}, "Set-Cookie": {"user_session=" + privateDetail}}}, nil
			})}}
			route := routeFor(home + "user/123/video")
			route.collectionQuery = privateDetail
			result, err := client.scanCollection(t.Context(), route, time.Second, 0)
			expectedPages := []string{"1", "2"}
			if errors.Is(tt.want, errCatalogTimeout) {
				expectedPages = append(expectedPages, "2")
			}
			if !errors.Is(err, tt.want) || len(result.items) != 0 || !slices.Equal(pages, expectedPages) {
				t.Fatalf("classification, pagination or retry was incorrect: pages %v, items %d, error %v", pages, len(result.items), err)
			}
			text := err.Error()
			if !strings.Contains(text, "2 ページ目") || strings.Contains(text, privateDetail) ||
				tt.rateLimited != strings.Contains(text, "しばらく待ってから") ||
				(errors.Is(tt.want, errCatalogTimeout) != strings.Contains(text, "再試行しても")) {
				t.Fatalf("unexpected error text: %s", text)
			}
		})
	}
}

func TestPublicMylistFormatFailureDiscardsResultsAndAllowsManualRetry(t *testing.T) {
	for _, priorTimeout := range []bool{false, true} {
		var pages []string
		firstScan := true
		client := catalog{http: &http.Client{Transport: requestFunc(func(req *http.Request) (*http.Response, error) {
			page := req.URL.Query().Get("page")
			pages = append(pages, page)
			if firstScan && page == "4" {
				if priorTimeout && len(pages) == 4 {
					return nil, context.DeadlineExceeded
				}
				return collectionResponse(map[string]any{"mylist": map[string]any{
					"items": []map[string]any{{"video": map[string]any{"title": "synthetic-private", "duration": "synthetic-private"}}},
				}}), nil
			}
			return collectionResponse(map[string]any{"mylist": map[string]any{"hasNext": page != "4", "totalItemCount": 4,
				"items": []map[string]any{{"video": map[string]any{"id": "sm" + page, "title": "target"}}},
			}}), nil
		})}}
		route := routeFor(home + "mylist/123")
		route.collectionQuery = "target"
		result, err := client.load(t.Context(), route)
		expectedPages, expectedCount := []string{"1", "2", "3", "4"}, "取得 1 回"
		if priorTimeout {
			expectedPages, expectedCount = append(expectedPages, "4"), "取得 2 回"
		}
		if !errors.Is(err, listDataShape) || len(result.items) != 0 || !slices.Equal(pages, expectedPages) ||
			!strings.Contains(err.Error(), "4 ページ目") || !strings.Contains(err.Error(), expectedCount) ||
			strings.Contains(err.Error(), "synthetic-private") {
			t.Fatalf("format failure returned partial results, retried unexpectedly, or leaked detail: pages %v, items %d, error %v", pages, len(result.items), err)
		}
		firstScan, pages = false, nil
		result, err = client.load(t.Context(), route)
		if err != nil || !slices.Equal(pages, []string{"1", "2", "3", "4"}) || len(result.items) != 4 || result.items[3].link != home+"watch/sm4" {
			t.Fatalf("manual retry did not restart and complete the list: pages %v, items %d, error %v", pages, len(result.items), err)
		}
	}
}

func TestCollectionFilterUsesTheSameFirstPublicListRequest(t *testing.T) {
	type request struct {
		method, url string
		header      http.Header
	}
	var requests []request
	client := newCatalog(func(string) (*http.Cookie, error) {
		t.Fatal("a public list requested a session")
		return nil, nil
	})
	client.http.Transport = requestFunc(func(req *http.Request) (*http.Response, error) {
		requests = append(requests, request{req.Method, req.URL.String(), req.Header.Clone()})
		return collectionResponse(map[string]any{"totalCount": 0, "items": []any{}}), nil
	})
	route := routeFor(home + "user/123/video")
	if _, err := client.load(t.Context(), route); err != nil {
		t.Fatal(err)
	}
	route.collectionQuery = "端末内だけのタイトル"
	if _, err := client.load(t.Context(), route); err != nil {
		t.Fatal(err)
	}
	if len(requests) != 2 || requests[0].method != http.MethodGet || !reflect.DeepEqual(requests[0], requests[1]) {
		t.Fatal("the ordinary page and full scan issued different first-page requests")
	}
}

func TestCollectionFilterCanRecoverAndRetriesAtMostOnce(t *testing.T) {
	for _, failLaterPage := range []bool{false, true} {
		var pages []string
		client := catalog{http: &http.Client{Transport: requestFunc(func(req *http.Request) (*http.Response, error) {
			page := req.URL.Query().Get("page")
			pages = append(pages, page)
			if len(pages) == 1 || page == "2" && failLaterPage {
				return nil, context.DeadlineExceeded
			}
			return collectionResponse(map[string]any{"hasNext": page == "1", "items": []map[string]any{
				{"essential": map[string]any{"id": "sm" + page, "title": "fixture"}},
			}}), nil
		})}}
		route := routeFor(home + "user/123/video")
		route.collectionQuery = "fixture"
		result, err := client.scanCollection(t.Context(), route, time.Second, 0)
		if !slices.Equal(pages, []string{"1", "1", "2"}) {
			t.Fatalf("retry did not stay within the scan's single allowance: %v", pages)
		}
		if failLaterPage {
			if !errors.Is(err, errCatalogTimeout) || len(result.items) != 0 || !strings.Contains(err.Error(), "2 ページ目") {
				t.Fatalf("failure after the allowance did not discard all matches: %v", err)
			}
		} else if err != nil || len(result.items) != 2 || result.items[0].link != home+"watch/sm1" {
			t.Fatalf("the scan did not recover and preserve the result order: %v", err)
		}
	}
}

func TestCollectionFilterUsesOneDeadlineAcrossRetryAndPages(t *testing.T) {
	var deadlines []time.Time
	client := catalog{http: &http.Client{Transport: requestFunc(func(req *http.Request) (*http.Response, error) {
		deadline, hasDeadline := req.Context().Deadline()
		if !hasDeadline {
			t.Fatal("request had no scan deadline")
		}
		deadlines = append(deadlines, deadline)
		switch len(deadlines) {
		case 1:
			return nil, context.DeadlineExceeded
		case 2:
			return collectionResponse(map[string]any{"hasNext": true, "items": []map[string]any{
				{"essential": map[string]any{"id": "sm1", "title": "fixture"}},
			}}), nil
		default:
			<-req.Context().Done()
			return nil, req.Context().Err()
		}
	})}}
	route := routeFor(home + "user/123/video")
	route.collectionQuery = "fixture"
	result, err := client.scanCollection(t.Context(), route, 100*time.Millisecond, 0)
	if !errors.Is(err, errCollectionDeadline) || !strings.Contains(err.Error(), "2 ページ目") || len(result.items) != 0 ||
		len(deadlines) != 3 || !deadlines[0].Equal(deadlines[1]) || !deadlines[0].Equal(deadlines[2]) {
		t.Fatalf("the scan timed out without honoring one budget across retry and pages: %v", err)
	}
}

func TestCollectionFilterCancelsDuringRetryDelay(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	requests := make(chan struct{}, 2)
	client := catalog{http: &http.Client{Transport: requestFunc(func(*http.Request) (*http.Response, error) {
		requests <- struct{}{}
		return nil, context.DeadlineExceeded
	})}}
	route := routeFor(home + "user/123/video")
	route.collectionQuery = "fixture"
	done := make(chan error, 1)
	go func() {
		_, err := client.scanCollection(ctx, route, 3*time.Second, 2*time.Second)
		done <- err
	}()
	select {
	case <-requests:
	case <-time.After(time.Second):
		t.Fatal("initial request did not start")
	}
	select {
	case err := <-done:
		t.Fatalf("the scan finished before cancellation: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancellation was reported as a network error: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceling did not interrupt the retry delay")
	}
	if len(requests) != 0 {
		t.Fatal("the canceled scan made a retry request")
	}
}

func TestCollectionFilterStopsAfterCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	requests := 0
	client := catalog{http: &http.Client{Transport: requestFunc(func(*http.Request) (*http.Response, error) {
		requests++
		cancel()
		return collectionResponse(map[string]any{"hasNext": true}), nil
	})}}
	route := routeFor(home + "user/123/video")
	route.collectionQuery = "fixture"
	result, err := client.load(ctx, route)
	if !errors.Is(err, context.Canceled) || requests != 1 || len(result.items) != 0 {
		t.Fatalf("cancellation did not abandon filtering: requests %d, items %d, error %v", requests, len(result.items), err)
	}
}

func TestCollectionFilterDoesNotSendPrivateRequestAfterCanceledSessionLookup(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	client := newCatalog(func(string) (*http.Cookie, error) {
		cancel()
		return &http.Cookie{Name: "user_session", Value: "fixture", Secure: true}, nil
	})
	client.http.Transport = requestFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("sent a request after canceling the session lookup")
		return nil, nil
	})
	route := routeFor(mylists + "#/123")
	route.collectionQuery = "fixture"
	if _, err := client.load(ctx, route); !errors.Is(err, context.Canceled) {
		t.Fatalf("the canceled scan returned a different error: %v", err)
	}
}

func TestCollectionFilterPreservesPrivateListAuthorization(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		for _, envelope := range []bool{false, true} {
			client := catalog{
				http: &http.Client{Transport: requestFunc(func(req *http.Request) (*http.Response, error) {
					if _, err := req.Cookie("user_session"); err != nil {
						t.Fatal("the approved private route did not receive its session")
					}
					if envelope {
						body, _ := json.Marshal(map[string]any{"meta": map[string]int{"status": status}})
						return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(body))}, nil
					}
					return &http.Response{StatusCode: status, Body: http.NoBody}, nil
				})},
				session: func(string) (*http.Cookie, error) {
					return &http.Cookie{Name: "user_session", Value: "fixture", Secure: true}, nil
				},
			}
			route := routeFor(mylists + "#/123")
			route.collectionQuery = "fixture"
			_, err := client.load(t.Context(), route)
			want := errSignIn
			if status == http.StatusForbidden {
				want = errAccessDenied
			}
			if !errors.Is(err, want) {
				t.Fatalf("status %d in envelope %t: %v", status, envelope, err)
			}
		}
	}
}

func TestCollectionFilterKeepsTheOfficialURLAndCanBeCleared(t *testing.T) {
	r := routeFor(home + "mylist/123?page=2")
	b := browser{navigation: []screenRoute{r}, closed: true, closeHelpAcknowledged: true}
	v := ui.NewTester(b.draw, 1260, 850)
	click := func(label string) {
		t.Helper()
		if err := v.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	click("一覧全体を絞り込む")
	if !v.Focused("一覧全体の動画タイトル") {
		t.Fatal("opening the title filter did not focus its input")
	}
	v.Type("  neko  ")
	click("絞り込む")
	filtered := b.navigation[b.index]
	if filtered.collectionQuery != "neko" || filtered.page != 0 || filtered.target != home+"mylist/123" {
		t.Fatalf("filter did not start from the complete collection: %+v", filtered)
	}
	click("絞り込みを解除")
	if cleared := b.navigation[b.index]; cleared.collectionQuery != "" || cleared.page != 0 || cleared.target != filtered.target {
		t.Fatalf("clear did not return to the default collection: %+v", cleared)
	}
	if !v.Focused("一覧全体を絞り込む") {
		t.Fatal("clearing the filter did not restore keyboard focus")
	}
}

func collectionResponse(data map[string]any) *http.Response {
	body, _ := json.Marshal(map[string]any{"meta": map[string]any{"status": 200}, "data": data})
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(body))}
}
