package main

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/sh4869221b/niconico-desktop-mygo/internal/nicourl"
)

const home = nicourl.Home
const mylists = home + "my/mylist"
const login = "https://account.nicovideo.jp/login"

var sortKey = regexp.MustCompile("^[a-z]{1,4}$")

func canonical(raw string) (string, string) {
	return canonicalNavigation(nicourl.ParseNavigation(raw))
}

func canonicalNavigation(u *url.URL) (string, string) {
	if u == nil {
		return "", ""
	}
	p := strings.Trim(u.EscapedPath(), "/")
	if strings.EqualFold(u.Hostname(), "nico.ms") {
		if nicourl.IsVideoID(p) {
			return home + "watch/" + strings.ToLower(p), "動画"
		}
		if id, ok := strings.CutPrefix(p, "series/"); ok && numeric(id, 12) {
			return home + p, "シリーズ"
		}
		return "", ""
	}
	if !nicourl.IsVideoHost(u.Hostname()) {
		return "", ""
	}
	if mode, encoded, ok := strings.Cut(p, "/"); ok && (mode == "search" || mode == "tag") && !strings.Contains(encoded, "/") {
		term, err := url.PathUnescape(encoded)
		if err != nil {
			return "", ""
		}
		link := nicourl.Search(term, mode == "tag")
		if link == "" {
			return "", ""
		}
		opts := url.Values{}
		query := u.Query()
		val := query.Get("sort")
		if _, known := findSearchSort(val); val != "" && (known || sortKey.MatchString(val)) {
			opts.Set("sort", val)
		}
		if val := query.Get("order"); val == "a" || val == "d" {
			opts.Set("order", val)
		}
		if q := opts.Encode(); q != "" {
			link += "?" + q
		}
		if mode == "tag" {
			return link, "タグ検索"
		}
		return link, "キーワード検索"
	}
	if p == "my/mylist" {
		if id, ok := strings.CutPrefix(u.EscapedFragment(), "/"); ok && numeric(id, 12) {
			return mylists + "#/" + id, "マイリスト"
		}
		return mylists, "マイリスト"
	}
	p = nicourl.NormalizeResourcePath(p)
	if p == "" {
		return "", ""
	}
	switch {
	case strings.HasPrefix(p, "watch/"):
		return home + p, "動画"
	case strings.HasPrefix(p, "series/") || strings.Contains(p, "/series"):
		return home + p, "シリーズ"
	case strings.Contains(p, "mylist"):
		return home + p, "マイリスト"
	default:
		return home + p, "ユーザー"
	}
}

func numeric(value string, max int) bool {
	return len(value) > 0 && len(value) <= max && strings.IndexFunc(value, func(r rune) bool { return r < '0' || r > '9' }) < 0
}

func goNicoListURL(raw string) string {
	u := nicourl.ParseNavigation(raw)
	if u == nil || !nicourl.IsVideoHost(u.Hostname()) {
		return ""
	}
	p := strings.Split(strings.TrimRight(u.EscapedPath(), "/"), "/")
	switch {
	case len(p) == 3 && p[1] == "my" && p[2] == "mylist":
		if id, yes := strings.CutPrefix(u.EscapedFragment(), "/"); yes && numeric(id, 12) {
			return home + "mylist/" + id
		}
	case len(p) == 3 && p[1] == "mylist":
		if numeric(p[2], 12) {
			return home + "mylist/" + p[2]
		}
	case (len(p) == 3 || (len(p) == 4 && p[3] == "video")) && p[1] == "user":
		if numeric(p[2], 9) {
			return home + "user/" + p[2]
		}
	case len(p) == 5 && p[1] == "user" && p[3] == "mylist":
		if numeric(p[2], 9) && numeric(p[4], 12) {
			return home + "mylist/" + p[4]
		}
	}
	return ""
}
