package main

import (
	"net/http"
	"testing"

	"github.com/sh4869221b/niconico-desktop-mygo/internal/nicourl"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

func TestVideoDetailsShowPublicIdentification(t *testing.T) {
	c := newCatalog(nil)
	c.http.Transport = requestFunc(func(*http.Request) (*http.Response, error) {
		return testResponse(200, `<nicovideo_thumb_response status="ok"><thumb><video_id>sm9</video_id><title>作品</title><length>2:30</length><first_retrieve>2020-01-02T03:04:05+09:00</first_retrieve><view_counter>123</view_counter><comment_num>0</comment_num><ch_id>123</ch_id><ch_name>公式名</ch_name></thumb></nicovideo_thumb_response>`), nil
	})
	r := routeFor(home + "watch/sm9")
	page, err := c.video(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	b := &browser{navigation: []screenRoute{r}, result: page, closed: true}
	v := ui.NewTester(b.draw, 1000, 700)
	for _, text := range []string{"動画ID: sm9", "長さ: 2:30", "投稿日: 2020-01-02", "再生: 123", "コメント: 0", "投稿者の種別: チャンネル"} {
		if !v.HasText(text) {
			t.Fatal("detail fact lost", text)
		}
	}
}

func TestVideoDetailsOmitMissingListValuesButKeepReportedZero(t *testing.T) {
	search := routeFor(nicourl.Search("検索する語句", false))
	watch := routeFor(home + "watch/sm9")
	for _, source := range []string{"snapshot", "account"} {
		t.Run(source, func(t *testing.T) {
			c := newCatalog(nil)
			c.http.Transport = requestFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == "/api/getthumbinfo/sm9" {
					return testResponse(200, `<r status="ok"><thumb><video_id>sm9</video_id><title>作品</title></thumb></r>`), nil
				}
				return testResponse(200, `{"meta":{"status":200,"totalCount":1},"data":[{"contentId":"sm9","title":"作品","lengthSeconds":null,"commentCounter":0,"userId":123}]}`), nil
			})
			var results catalogPage
			if source == "snapshot" {
				var err error
				results, err = c.publicSearch(t.Context(), search)
				if err != nil {
					t.Fatal(err)
				}
			} else {
				v, err := decodeJSON[apiVideo]([]byte(`{"id":"sm9","title":"作品","duration":null,"count":{"comment":0},"owner":{"id":123,"ownerType":"user"}}`))
				if err != nil {
					t.Fatal(err)
				}
				item, ok := v.card()
				if !ok {
					t.Fatal("account result missing")
				}
				results = catalogPage{items: []card{item}}
			}
			b := &browser{index: -1, closed: true, closeHelpAcknowledged: true}
			b.navigate(search.target)
			b.result = results
			v := ui.NewTester(b.draw, 1000, 700)
			if err := v.Click("作品"); err != nil {
				t.Fatal(err)
			}
			if b.navigation[b.index].link != watch.link {
				t.Fatal("list item did not select its detail page")
			}
			public, err := c.video(t.Context(), watch)
			if err != nil {
				t.Fatal(err)
			}
			public.details = public.details.withFallback(b.knownVideoDetails[watch.link])
			b.result = public
			detail := ui.NewTester(b.draw, 1000, 700)
			if detail.HasText("長さ:") || detail.HasText("再生:") || !detail.HasText("コメント: 0") || !detail.HasText("投稿者の種別: ユーザー") {
				t.Fatalf("details gave missing and present fields the wrong treatment: %v", detail.Texts())
			}
		})
	}
}

func TestVideoDetailsCarryOnlySelectedKnownFacts(t *testing.T) {
	item, _ := makeVideo("sm9", "一覧で見た作品", 120, 50, 7)
	b := &browser{navigation: []screenRoute{routeFor(home)}, result: catalogPage{items: []card{item}}, closed: true}
	b.navigate(item.link)
	fallback := b.knownVideoDetails[item.link]
	if fallback.duration != "2:00" || fallback.views != "50" {
		t.Fatal("selected list facts not carried")
	}
	public := videoDetails{views: "123", posted: "2026-01-01"}.withFallback(fallback)
	if public.views != "123" || public.duration != "2:00" || public.comments != "7" {
		t.Fatal("known facts did not fill only absent values", public)
	}
	if b.knownVideoDetails[home+"watch/sm10"] != (videoDetails{}) {
		t.Fatal("facts reused for another video")
	}
}
