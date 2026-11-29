package main

import "testing"

func TestCanonical(t *testing.T) {
	if u, k := canonical(home + "tag/C%2B%2B?page=4&ref=tracking&sort=f&order=d#x"); u != home+"tag/C%2B%2B?order=d&sort=f" || k != "タグ検索" {
		t.Errorf("%s %s", u, k)
	}
	if u, k := canonical("https://nico.ms/SM9?ref=abc"); u != home+"watch/sm9" || k != "動画" {
		t.Errorf("%s %s", u, k)
	}
	if u, _ := canonical(login + "?token=test"); u != "" {
		t.Fatal("account route saved")
	}
}

func TestCopyUsesCLIPaths(t *testing.T) {
	for _, c := range []struct{ raw, want string }{
		{home + "user/123/video/?ref=x#top", home + "user/123"},
		{home + "user/123", home + "user/123"},
		{home + "mylist/99?ref=x", home + "mylist/99"},
		{home + "user/123/mylist/99?ref=x", home + "mylist/99"},
		{mylists + "/?ref=x#/123456789012", home + "mylist/123456789012"},
		{mylists + "/#/99/1", ""}, {mylists, ""}, {home + "user/123/mylist", ""},
		{home + "user/123/series/38", ""}, {home + "watch/sm9", ""},
		{home + "user/1234567890/video", ""}, {home + "mylist/1234567890123", ""},
		{home + "mylist/１２３", ""}, {home + "mylist/%31", ""}, {home + "search/test", ""},
		{"https://account.nicovideo.jp/user/123", ""}, {"https://www.nicovideo.jp.evil.test/user/123", ""},
	} {
		if got := goNicoListURL(c.raw); got != c.want {
			t.Errorf("%q = %q, want %q", c.raw, got, c.want)
		}
	}
}
