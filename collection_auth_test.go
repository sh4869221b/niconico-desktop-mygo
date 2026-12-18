package main

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sh4869221b/niconico-mygo-shared/mygo"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

func TestOwnCollectionFilterThroughAuthenticatedRoute(t *testing.T) {
	const (
		listPath   = "/v1/users/me/mylists"
		listName   = "非公開の検証用マイリスト"
		matchTitle = "次ページの検証用タイトル"
		matchURL   = home + "watch/sm525"
	)
	now := time.Unix(2000, 0)
	expiry := now.Add(time.Hour)
	cookieReads, authenticatedRequests := 0, 0
	listCookies := func(filter mygo.CookieFilter) ([]mygo.Cookie, error) {
		cookieReads++
		if filter.Name != "user_session" || !strings.HasPrefix(filter.URL, "https://"+apiHost+"/") ||
			strings.Contains(filter.URL, "q=") {
			t.Fatal("the profile was queried outside the approved scope")
		}
		return []mygo.Cookie{
			{Name: "user_session", Value: "expired", Domain: ".nicovideo.jp", Secure: true, Expires: expiry.Add(-2 * time.Hour)},
			{Name: "user_session", Value: "fixture", Domain: ".nicovideo.jp", Secure: true, Expires: expiry},
		}, nil
	}
	client := newCatalog(func(target string) (*http.Cookie, error) {
		return readSessionCookie(listCookies, target, now)
	})
	var listPages []string
	client.http.Transport = requestFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != apiHost {
			t.Fatal("unexpected transport host")
		}
		if req.URL.Path == "/v3/users/456/videos" {
			if req.Header.Get("Cookie") != "" {
				t.Fatal("the private session reached the public list endpoint")
			}
			return collectionResponse(map[string]any{"totalCount": 0, "items": []any{}}), nil
		}
		authenticatedRequests++
		cookie, err := req.Cookie("user_session")
		if err != nil || cookie.Value != "fixture" || req.URL.Query().Has("q") {
			t.Fatal("the private request had the wrong session or sent the local title")
		}
		switch req.URL.Path {
		case accountStatusPath:
			return collectionResponse(map[string]any{"isPremium": false}), nil
		case listPath:
			return collectionResponse(map[string]any{"mylists": []map[string]any{
				{"id": 123, "name": listName, "isPublic": false, "itemsCount": pageSize + 1},
			}}), nil
		case listPath + "/123":
			q := req.URL.Query()
			page := q.Get("page")
			listPages = append(listPages, page)
			if q.Get("pageSize") != fmt.Sprint(pageSize) || q.Has("sortKey") || q.Has("sortOrder") {
				t.Fatal("the private list request changed the default pagination or order")
			}
			rows := make([]map[string]any, 0, pageSize)
			switch page {
			case "1":
				for i := range pageSize {
					rows = append(rows, map[string]any{"video": map[string]string{
						"id": fmt.Sprintf("sm%d", 501+i), "title": "最初のページの動画",
					}})
				}
			case "2":
				rows = append(rows, map[string]any{"video": map[string]string{"id": "sm525", "title": matchTitle}})
			default:
				t.Fatalf("unexpected list page %q", page)
			}
			return collectionResponse(map[string]any{"mylist": map[string]any{
				"name": listName, "totalItemCount": pageSize + 1, "items": rows,
			}}), nil
		default:
			t.Fatalf("unexpected private endpoint %q", req.URL.Path)
			return nil, nil
		}
	})
	state := client.checkLogin(t.Context())
	if state != loginAuthenticated {
		t.Fatal("the normal account check did not recognize the fixture session")
	}
	b := &browser{index: -1, closed: true, closeHelpAcknowledged: true, loginState: state}
	b.navigate(home)
	view := ui.NewTester(b.draw, 1260, 850)
	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	load := func() error {
		t.Helper()
		// Apply catalog results synchronously to the headless view.
		route := b.navigation[b.index]
		ticket := b.loginEvidence.issue()
		page, err := client.load(t.Context(), route)
		if route.ownList() {
			var retry bool
			err, retry = b.ownListLoginResult(ticket, err)
			if retry {
				t.Fatal("a synchronous result requested a retry")
			}
		}
		b.presentNativeResult(page, err)
		view.Frame()
		return err
	}
	click("マイリスト")
	if err := load(); err != nil {
		t.Fatal(err)
	}
	click(listName)
	if err := load(); err != nil || len(b.result.items) != pageSize || !b.result.more {
		t.Fatalf("the private list did not open on its first page: %v", err)
	}
	click("一覧全体を絞り込む")
	view.Type(matchTitle)
	click("絞り込む")
	if err := load(); err != nil || !view.HasText("一覧全体から 1 件") ||
		len(b.result.items) != 1 || b.result.items[0].link != matchURL {
		t.Fatalf("the private collection did not return the second-page video: %v", err)
	}
	click(matchTitle)
	if b.current() != matchURL {
		t.Fatal("the result did not open the matching video")
	}
	b.moveNative(-1)
	view.Frame()
	click("絞り込みを解除")
	if err := load(); err != nil || !b.result.more || len(b.result.items) != pageSize ||
		b.result.items[0].link != home+"watch/sm501" || !slices.Equal(listPages, []string{"1", "1", "2", "1"}) {
		t.Fatalf("clearing did not restore the first page and default order: %v", err)
	}
	click("次へ")
	if err := load(); err != nil || len(b.result.items) != 1 || b.result.items[0].link != matchURL ||
		!slices.Equal(listPages, []string{"1", "1", "2", "1", "2"}) {
		t.Fatalf("paging the restored list did not reach the same second page: %v", err)
	}
	if _, err := client.load(t.Context(), routeFor(home+"user/456/video")); err != nil || cookieReads != authenticatedRequests {
		t.Fatalf("the public list requested private session data: %v", err)
	}

	now = expiry
	requests := authenticatedRequests
	if err := load(); !errors.Is(err, errSignIn) || len(b.result.items) != 0 ||
		authenticatedRequests != requests || !view.HasText("ニコニコにログイン") {
		t.Fatalf("an expired session left private results visible or sent a request: %v", err)
	}
}
