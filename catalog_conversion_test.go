package main

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/sh4869221b/niconico-mygo-shared/mygo"
)

func TestCatalogListEnvelopeErrorsPreserveScope(t *testing.T) {
	for _, tc := range []struct {
		doc     string
		private bool
		want    error
	}{
		{"{", false, listEnvelopeSyntax},
		{`{"meta":{"status":"200"}}`, false, listEnvelopeShape},
		{`{"meta":{}}`, false, listEnvelopeStatus},
		{`{"meta":{"status":401}}`, false, catalogListAPIStatus(http.StatusUnauthorized)},
		{`{"meta":{"status":401}}`, true, errSignIn},
		{`{"meta":{"status":403}}`, true, errAccessDenied},
		{`{"meta":{"status":200},"data":null}`, false, listDataMissing},
		{`{"meta":{"status":200},"data":{"items":"invalid"}}`, false, listDataShape},
	} {
		got, err := decodeListResponse([]byte(tc.doc), tc.private)
		if got != nil || !errors.Is(err, tc.want) {
			t.Fatalf("private=%t doc=%q, got %+v %v, want %v", tc.private, tc.doc, got, err, tc.want)
		}
	}
}

func TestCatalogListRowsRetainOrderAndScope(t *testing.T) {
	const doc = `{"meta":{"status":200},"data":{"mylist":{"name":"saved","hasNext":false,
		"totalItemCount":500,"items":[{"watchId":"sm9","video":{"title":"fixture"}},
		{"watchId":"sm10"},{"video":{"id":"sm11","requireSensitiveMasking":true,
		 "thumbnail":{"url":"https://nicovideo.cdn.nimg.jp/thumbnails/11/11"}}}]}}}`
	data, err := decodeListResponse([]byte(doc), false)
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range []screenRoute{routeFor(home + "mylist/42"), routeFor(mylists + "#/42")} {
		page := newListPage(route)
		if err := page.applyList(route, data); err != nil {
			t.Fatal(err)
		}
		if page.rawCount != 3 || len(page.items) != 3 || page.items[0].link != home+"watch/sm9" || page.items[1].link != "" ||
			!page.items[2].masked || page.items[2].thumbnail != "" || page.more || page.snapshotVideoMetadata == route.ownList() {
			t.Fatalf("wrong mapping for %s: %+v", route.target, page)
		}
		if data.Mylist.Items[0].Video.ID != "" {
			t.Fatal("mapping modified the response")
		}
	}
}

func TestSearchRowsKeepUnavailableSlotsAndBounds(t *testing.T) {
	initial := catalogPage{title: "fixture"}
	account, err := initial.decodeAccountPage([]byte(`{"meta":{"status":200},"data":{"hasNext":false,"totalCount":999,"items":[{},{"id":"sm12"}]}}`), 0, true)
	if err != nil || account.rawCount != 2 || account.more || len(account.items) != 2 || account.items[0].link != "" ||
		account.items[1].link != home+"watch/sm12" || account.searchMode != signedInSearchMode {
		t.Fatalf("account page: %+v, %v", account, err)
	}
	initial.searchMode = snapshotSearchMode
	snapshot, err := initial.decodeSnapshotPage([]byte(`{"meta":{"status":200,"totalCount":500000},"data":[{},{"contentId":"sm12"}]}`), initial.lastSearchPage())
	if err != nil || snapshot.more || snapshot.rawCount != 2 || len(snapshot.items) != 2 || snapshot.items[1].link != account.items[1].link {
		t.Fatalf("snapshot page: %+v, %v", snapshot, err)
	}
}

func TestVideoPageHistoryRequiresMatchingID(t *testing.T) {
	now := time.Unix(1000, 0)
	for _, tc := range []struct {
		id                 string
		accepted, retained bool
	}{
		{"sm9", true, true}, {"SM9", true, true}, {"", true, false}, {"sm1", false, false},
	} {
		content := `<nicovideo_thumb_response status="ok"><thumb><video_id>` + tc.id + `</video_id><title>sample</title></thumb></nicovideo_thumb_response>`
		page, err := decodeVideoPage([]byte(content), "sm9", now)
		if (err == nil) != tc.accepted || page.publicDetailAt.Equal(now) != tc.retained {
			t.Fatalf("id=%q, retained at %v, err=%v", tc.id, page.publicDetailAt, err)
		}
	}
}

func TestPlaybackAndCatalogSessionScopesRemainDistinct(t *testing.T) {
	now := time.Unix(1000, 0)
	list := func(filter mygo.CookieFilter) ([]mygo.Cookie, error) {
		if filter.Name != "user_session" {
			t.Fatal("unexpected cookie")
		}
		return []mygo.Cookie{
			{Name: "user_session", Secure: true, Domain: apiHost, Value: "catalog"},
			{Name: "user_session", Secure: true, Domain: ".nicovideo.jp", Value: "expired", Expires: now},
			{Name: "user_session", Secure: false, Domain: ".nicovideo.jp", Value: "insecure"},
			{Name: "user_session", Secure: true, Domain: ".nicovideo.jp", Value: "fixture"},
		}, nil
	}
	access, err := readSessionCookie(list, "https://"+apiHost+accountStatusPath, now)
	if err != nil || access.Value != "catalog" {
		t.Fatal("catalog did not accept an API cookie")
	}
	media, err := readPlaybackCookie(list, now)
	if err != nil || media.Value != "fixture" || !media.HttpOnly || !media.Secure {
		t.Fatal("playback accepted an API-only, expired or insecure cookie")
	}
}
