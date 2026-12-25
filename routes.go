package main

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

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

const maxCatalogPage = 4166 // zero based, preserves the accepted range of existing browse links

var watchSegment = regexp.MustCompile(`^(?:(?:sm|nm|so)?[0-9]{1,20})$`)

type screenKind uint8

const (
	screenOfficial screenKind = iota
	screenHome
	screenSearch
	screenUser
	screenUserLists
	screenList
	screenOwnLists
	screenOwnList
	screenVideo
	screenUserSeries
	screenSeries
)

type screenRoute struct {
	kind            screenKind
	link            string // canonical link used for identity and API parameters
	target          string // URL opened by the player or the official page button
	key             string
	collectionQuery string // local title filter, never part of the official target
	page            int    // zero based
	officialBrowse  bool   // recognized browse page whose conditions require the official UI
}

// Catalog rows and saved history normally contain an exact desktop watch
// URL. All other forms, including query strings, use the full URL parser.
func desktopWatchRoute(raw string) (screenRoute, bool) {
	id, ok := strings.CutPrefix(raw, home+"watch/")
	if !ok || !watchSegment.MatchString(id) {
		return screenRoute{}, false
	}
	return screenRoute{kind: screenVideo, key: id, link: raw, target: raw}, true
}

// A navigationTarget pairs the requested screen with the identity used by
// saved entries and links in descriptions.
type navigationTarget struct {
	canonical, kind string
	route           screenRoute
}

func resolveNavigation(raw string) navigationTarget {
	if r, ok := desktopWatchRoute(raw); ok {
		return navigationTarget{canonical: raw, kind: "動画", route: r}
	}
	parsed := nicourl.ParseNavigation(raw)
	link, kind := canonicalNavigation(parsed)
	return navigationTarget{canonical: link, kind: kind, route: routeForNavigation(raw, parsed, link, kind)}
}

func routeFor(raw string) screenRoute {
	return resolveNavigation(raw).route
}

func (r screenRoute) ownList() bool { return r.kind == screenOwnLists || r.kind == screenOwnList }

func (r screenRoute) browsesInMain() bool {
	return r.officialBrowse || r.kind != screenVideo && r.kind != screenOfficial
}

func (r screenRoute) isSearchPage() bool {
	return r.kind == screenSearch || r.officialBrowse &&
		(strings.HasPrefix(r.link, home+"search/") || strings.HasPrefix(r.link, home+"tag/"))
}

func routeForNavigation(raw string, input *url.URL, link, kind string) screenRoute {
	r := screenRoute{target: raw}
	if input == nil {
		return r
	}
	if nicourl.IsVideoHost(input.Hostname()) && strings.Trim(input.Path, "/") == "" {
		r.kind, r.link = screenHome, home
		return r
	}
	if link == mylists {
		r.kind, r.link = screenOwnLists, link
		return r
	}
	if id, ok := strings.CutPrefix(link, mylists+"#/"); ok {
		r.kind, r.link, r.key = screenOwnList, link, id
		return r
	}
	if link == "" {
		return r
	}
	u, _ := url.Parse(link)
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	r.link, r.key = link, parts[len(parts)-1]
	switch kind {
	case "タグ検索", "キーワード検索":
		_, term, _ := strings.Cut(strings.TrimLeft(u.EscapedPath(), "/"), "/")
		r.key, _ = url.PathUnescape(term)
		page, ok := nativeSearchPage(input)
		if !ok {
			r.officialBrowse = true
			return r
		}
		r.kind, r.page = screenSearch, page
	case "動画":
		if watchSegment.MatchString(r.key) {
			r.kind = screenVideo
			// Use the desktop watch page for mobile and short links too.
			u.RawQuery, u.ForceQuery = input.RawQuery, input.ForceQuery
			u.Fragment, u.RawFragment = input.Fragment, input.RawFragment
			r.target = u.String()
		}
	case "ユーザー":
		if numeric(parts[1], 9) {
			page, ok := nativeUserVideoPage(input)
			if !ok {
				r.officialBrowse = true
				return r
			}
			r.kind, r.key, r.page = screenUser, parts[1], page
		}
	case "マイリスト":
		if len(parts) == 3 && parts[0] == "user" && numeric(parts[1], 9) {
			r.kind, r.key = screenUserLists, parts[1]
		} else if goNicoListURL(link) != "" && numeric(r.key, 12) {
			page, ok := desktopListPage(input)
			if !ok {
				r.officialBrowse = true
				return r
			}
			r.kind, r.page = screenList, page
		}
	case "シリーズ":
		kind, key := screenSeries, r.key
		if parts[0] == "user" {
			if !numeric(parts[1], 9) {
				return r
			}
			if len(parts) == 3 {
				kind, key = screenUserSeries, parts[1]
			}
		}
		if !numeric(key, 12) {
			return r
		}
		u.RawQuery = input.RawQuery
		page, ok := desktopListPage(u)
		if !ok {
			r.officialBrowse = true
			return r
		}
		r.kind, r.key, r.page, r.target = kind, key, page, u.String()
	}
	return r
}

func pageIndex(value string) (int, bool) {
	page, err := strconv.Atoi(value)
	return page - 1, numeric(value, len(value)) && err == nil && page > 0 && page <= maxCatalogPage+1
}

func nativeUserVideoPage(u *url.URL) (int, bool) {
	if u.RawQuery != "" && !strings.HasSuffix(strings.TrimRight(u.Path, "/"), "/video") {
		return 0, false
	}
	return desktopListPage(u)
}

func desktopListPage(u *url.URL) (int, bool) {
	if u.RawQuery == "" {
		return 0, true
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(query) != 1 || len(query["page"]) != 1 ||
		!strings.EqualFold(u.Hostname(), "www.nicovideo.jp") {
		return 0, false
	}
	return pageIndex(query.Get("page"))
}

func nativeSearchPage(u *url.URL) (int, bool) {
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return 0, false
	}
	page := 0
	for key, values := range query {
		if len(values) != 1 {
			return 0, false
		}
		value := values[0]
		switch key {
		case "page":
			var ok bool
			if page, ok = pageIndex(value); !ok {
				return 0, false
			}
		case "sort":
			if _, ok := findSearchSort(value); !ok {
				return 0, false
			}
		case "order":
			if value != "a" && value != "d" {
				return 0, false
			}
		default:
			return 0, false
		}
	}
	return page, true
}

func (r screenRoute) withPage(page int) screenRoute {
	r.page = page
	if r.kind == screenSearch || r.kind == screenUser || r.kind == screenList || r.kind == screenUserSeries || r.kind == screenSeries {
		u, _ := url.Parse(r.target)
		if r.kind == screenUser || r.kind == screenList {
			u.Host = "www.nicovideo.jp"
		}
		if r.kind == screenUser {
			u.Path, u.RawPath = "/user/"+r.key+"/video", ""
		}
		query := u.Query()
		if page == 0 {
			query.Del("page")
		} else {
			query.Set("page", strconv.Itoa(page+1))
		}
		u.RawQuery = query.Encode()
		r.target = u.String()
	}
	return r
}

func (r screenRoute) startTime() time.Duration {
	d, _ := r.explicitStartTime()
	return d
}

func (r screenRoute) explicitStartTime() (time.Duration, bool) {
	if !strings.Contains(r.target, "?") {
		return 0, false
	}
	u, _ := url.Parse(r.target)
	seconds, err := strconv.ParseUint(u.Query().Get("from"), 10, 64)
	if err != nil || seconds > uint64((1<<63-1)/time.Second) {
		return 0, false
	}
	return time.Duration(seconds) * time.Second, true
}
