package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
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

func TestCollectionFilterClassifiesFailuresWithoutExposingRequestData(t *testing.T) {
	const privateDetail = "fixture-private-detail"
	for _, tt := range []struct {
		name        string
		status      int
		response    string
		transport   error
		want        error
		rateLimited bool
	}{
		{name: "HTTP limit", status: http.StatusTooManyRequests, response: privateDetail,
			want: catalogHTTPStatus(http.StatusTooManyRequests), rateLimited: true},
		{name: "API limit", status: http.StatusOK, response: `{"meta":{"status":429,"message":"` + privateDetail + `"},"data":"` + privateDetail + `"}`,
			want: catalogListAPIStatus(http.StatusTooManyRequests), rateLimited: true},
		{name: "API failure", status: http.StatusOK, response: `{"meta":{"status":503,"message":"` + privateDetail + `"}}`,
			want: catalogListAPIStatus(http.StatusServiceUnavailable)},
		{name: "malformed JSON", status: http.StatusOK, response: `{"raw":` + privateDetail, want: errCatalogListFormat},
		{name: "missing success data", status: http.StatusOK, response: `{"meta":{"status":200},"data":null}`, want: errCatalogListFormat},
		{name: "unexpected API envelope", status: http.StatusOK, response: `{"error":"` + privateDetail + `"}`, want: errCatalogListFormat},
		{name: "timeout", transport: &url.Error{URL: "https://example.invalid/" + privateDetail, Err: context.DeadlineExceeded},
			want: errCatalogTimeout},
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
				return &http.Response{StatusCode: tt.status, Body: io.NopCloser(strings.NewReader(tt.response)),
					Header: http.Header{"Retry-After": {"120"}, "Set-Cookie": {"user_session=" + privateDetail}}}, nil
			})}}
			route := routeFor(home + "user/123/video")
			route.collectionQuery = privateDetail
			result, err := client.load(t.Context(), route)
			if !errors.Is(err, tt.want) || len(result.items) != 0 || !slices.Equal(pages, []string{"1", "2"}) {
				t.Fatalf("classification, pagination or retry was incorrect: pages %v, items %d, error %v", pages, len(result.items), err)
			}
			text := err.Error()
			if !strings.Contains(text, "2 ページ目") || strings.Contains(text, privateDetail) ||
				tt.rateLimited != strings.Contains(text, "しばらく待ってから") {
				t.Fatalf("unexpected error text: %s", text)
			}
		})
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
