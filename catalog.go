package main

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/sh4869221b/niconico-desktop-mygo/internal/nicourl"
	"github.com/sh4869221b/niconico-mygo-shared/bounded"
	"github.com/sh4869221b/niconico-mygo-shared/playback"
)

const apiHost = "nvapi.nicovideo.jp"
const snapshotHost = "snapshot.search.nicovideo.jp"
const snapshotSearchPath = "/api/v2/snapshot/video/contents/search"
const pageSize = 24
const userVideoPageSize = 100
const publicMylistPageSize = 100
const maxCatalogPage = 4166 // zero based, preserves the accepted range of existing browse links
const responseLimit = 4 << 20
const publicDetailHistoryLimit = 64 << 10
const catalogRequestTimeout = 12 * time.Second

var errSessionUnavailable = errors.New("ログイン情報を確認できません。ログイン状態を再確認してください")
var errAccessDenied = errors.New("この一覧を閲覧する権限がありません。アカウントと公開設定を確認してください")
var errCatalogNetwork = errors.New("通信に失敗しました")
var errCatalogTimeout = errors.New("通信がタイムアウトしました")
var errCatalogBody = errors.New("応答を読み取れませんでした")
var errCatalogListFormat = errors.New("一覧の応答形式を確認できませんでした")

var errSignIn = errors.New("ニコニコへのログインが必要です")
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

func routeFor(raw string) screenRoute {
	if r, ok := desktopWatchRoute(raw); ok {
		return r
	}
	input := nicourl.ParseNavigation(raw)
	link, kind := canonicalNavigation(input)
	return routeForNavigation(raw, input, link, kind)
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

type card struct {
	link, title, summary, owner, ownerName, thumbnail string
	tags                                              []string
	tagsKnown                                         bool
	details                                           videoDetails
	external                                          bool
	sortMetrics                                       map[string]string
	masked                                            bool
}

type catalogPage struct {
	title, summary, author    string
	searchMode                string
	hasSnapshotTags           bool
	hasSnapshotPosted         bool
	snapshotVideoMetadata     bool // successful anonymous video list, safe to look up publicly
	items, links              []card
	description               []descriptionPart
	tags                      []string
	tagsKnown                 bool
	publisher                 videoPublisher
	details                   videoDetails
	emptyNotice               string
	more                      bool
	total                     *int
	rawCount                  int
	collectionPaginationKnown bool
	publicDetailAt            time.Time
	collectionScanAt          time.Time
	collectionRefiltered      bool
}

type catalog struct {
	http *http.Client
	// Reads a matching cookie from this app's profile only, on approved account API routes.
	session func(target string) (*http.Cookie, error)
}

func newCatalog(session func(string) (*http.Cookie, error)) catalog {
	return catalog{session: session, http: &http.Client{
		Timeout: catalogRequestTimeout,
		// Do not forward credentials, even on a redirect to another Niconico host.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func sessionEndpoint(u *url.URL) bool {
	if u.Scheme != "https" || u.Host != apiHost || u.User != nil {
		return false
	}
	if u.Path == accountSearchPath || u.Path == accountStatusPath {
		return true
	}
	if id, ok := strings.CutPrefix(u.Path, "/v2/series/"); ok && numeric(id, 12) {
		return true
	}
	if user, ok := strings.CutPrefix(u.Path, "/v1/users/"); ok {
		if id, ok := strings.CutSuffix(user, "/series"); ok && numeric(id, 9) {
			return true
		}
	}
	const base = "/v1/users/me/mylists"
	id, ok := strings.CutPrefix(u.Path, base+"/")
	return u.Path == base || ok && numeric(id, 12)
}

func (c catalog) request(ctx context.Context, host, path string, q url.Values, private bool) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch host {
	case apiHost, snapshotHost, "ext.nicovideo.jp":
	default:
		return nil, errors.New("未対応の接続先です")
	}
	target := url.URL{Scheme: "https", Host: host, Path: path, RawQuery: q.Encode()}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, errors.New("リクエストを作成できません")
	}
	req.Header.Set("User-Agent", "NiconicoDesktopMyGo/native-ui")
	if host == apiHost {
		req.Header.Set("X-Frontend-Id", "6")
		req.Header.Set("X-Frontend-Version", "0")
		req.Header.Set("Accept", "application/json")
	}
	if private {
		if !sessionEndpoint(&target) || c.session == nil {
			return nil, errSignIn
		}
		cookie, err := c.session(target.String())
		if canceled := ctx.Err(); canceled != nil {
			return nil, canceled
		}
		if err != nil && !errors.Is(err, errSignIn) {
			return nil, errSessionUnavailable
		}
		if err != nil || cookie == nil || cookie.Name != "user_session" || !cookie.Secure ||
			cookie.Value == "" || cookie.Valid() != nil {
			return nil, errSignIn
		}
		req.AddCookie(cookie)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, safeCatalogRequestError(ctx, err, errCatalogNetwork, catalogHeaderTimeout)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		if private && res.StatusCode == 401 {
			return nil, errSignIn
		}
		if private && res.StatusCode == 403 && path != accountStatusPath {
			return nil, errAccessDenied
		}
		return nil, catalogHTTPStatus(res.StatusCode)
	}
	data, err := bounded.Read(res.Body, res.ContentLength, responseLimit)
	if err != nil || len(data) > responseLimit {
		return nil, safeCatalogRequestError(ctx, err, errCatalogBody, catalogBodyTimeout)
	}
	return data, nil
}

func safeCatalogRequestError(ctx context.Context, err, fallback error, timeout catalogTimeoutStage) error {
	// Transport errors can include request URLs. Keep only the classification.
	if cause := ctx.Err(); cause != nil {
		err = cause
	}
	var networkError net.Error
	switch {
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &networkError) && networkError.Timeout():
		return timeout
	default:
		return fallback
	}
}

type catalogTimeoutStage string

const (
	catalogHeaderTimeout catalogTimeoutStage = "接続または応答ヘッダー待ち"
	catalogBodyTimeout   catalogTimeoutStage = "応答本文の読み込み中"
)

func (stage catalogTimeoutStage) Error() string {
	return errCatalogTimeout.Error() + "（" + string(stage) + "）"
}

func (catalogTimeoutStage) Unwrap() error { return errCatalogTimeout }

type catalogHTTPStatus int

func (s catalogHTTPStatus) Error() string {
	return fmt.Sprintf("ニコニコから取得できませんでした（HTTP %d）", s)
}

type catalogListAPIStatus int

func (s catalogListAPIStatus) Error() string {
	return fmt.Sprintf("一覧 API がエラーを返しました（API ステータス %d）", s)
}

type catalogListFormatStage string

const (
	listEnvelopeSyntax  catalogListFormatStage = "外側の JSON 構文"
	listEnvelopeShape   catalogListFormatStage = "外側の JSON 項目の型"
	listEnvelopeStatus  catalogListFormatStage = "API ステータスの欠落または範囲外"
	listDataMissing     catalogListFormatStage = "一覧データの欠落"
	listDataShape       catalogListFormatStage = "一覧データまたは行の項目の型"
	listContentsMissing catalogListFormatStage = "マイリスト項目の欠落"
)

func (s catalogListFormatStage) Error() string {
	return errCatalogListFormat.Error() + "（" + string(s) + "）"
}

func (catalogListFormatStage) Unwrap() error { return errCatalogListFormat }

func decodeJSON[T any](b []byte) (T, error) {
	var result T
	if err := json.Unmarshal(b, &result); err != nil {
		return result, errors.New("未対応の応答形式です")
	}
	return result, nil
}

func makeVideo(id, title string, duration, views, comments int) (card, bool) {
	return makeOptionalVideo(id, title, &duration, &views, &comments)
}

func searchParameters(r screenRoute) url.Values {
	u, _ := url.Parse(r.link)
	targets := "title,description,tags"
	if strings.HasPrefix(u.Path, "/tag/") {
		targets = "tagsExact"
	}
	sort, ascending := r.searchSort()
	direction := "-"
	if ascending {
		direction = "+"
	}
	return url.Values{"q": {r.key}, "targets": {targets},
		"fields": {"contentId,title,lengthSeconds,viewCounter,commentCounter,thumbnailUrl,tags,userId,channelId,startTime,lastCommentTime,likeCounter,mylistCounter"},
		"_sort":  {direction + sort.snapshotKey}, "_limit": {strconv.Itoa(searchPageSize)}, "_offset": {strconv.Itoa(r.page * searchPageSize)},
		"_context": {"NiconicoDesktopMyGo"}}
}

func (c catalog) search(ctx context.Context, r screenRoute) (catalogPage, error) {
	if c.session != nil {
		result, err := c.accountSearch(ctx, r, true)
		if !errors.Is(err, errSignIn) {
			return result, err
		}
	}
	result, err := c.accountSearch(ctx, r, false)
	sort, _ := r.searchSort()
	if err != nil && ctx.Err() == nil && sort.snapshotKey != "" && r.page*searchPageSize < snapshotResultLimit {
		return c.publicSearch(ctx, r)
	}
	return result, err
}

func (c catalog) publicSearch(ctx context.Context, r screenRoute) (catalogPage, error) {
	data, err := c.request(ctx, snapshotHost, snapshotSearchPath, searchParameters(r), false)
	p := catalogPage{title: r.key, searchMode: "スナップショット検索"}
	if err != nil {
		return p, err
	}
	type row struct {
		ContentID, Title, ThumbnailURL             string
		StartTime, LastCommentTime                 string
		LikeCounter, MylistCounter                 *int
		LengthSeconds, ViewCounter, CommentCounter *int
		Tags                                       json.RawMessage
		UserID, ChannelID                          json.RawMessage
	}
	result, err := decodeJSON[struct {
		Meta struct {
			Status     int
			TotalCount *int
		}
		Data []row
	}](data)
	if err != nil || result.Meta.Status != 200 || result.Data == nil {
		return p, errors.New("検索結果を取得できませんでした")
	}
	p.total, p.rawCount = result.Meta.TotalCount, len(result.Data)
	p.more = r.page < p.lastSearchPage() && (p.total != nil || p.rawCount == searchPageSize)
	p.items = make([]card, 0, len(result.Data))
	for _, item := range result.Data {
		if v, ok := makeOptionalVideo(item.ContentID, item.Title, item.LengthSeconds, item.ViewCounter, item.CommentCounter); ok {
			v.thumbnail = normalizeThumbnailURL(item.ThumbnailURL)
			v.setSearchMetrics(item.StartTime, item.LastCommentTime, item.LikeCounter, item.MylistCounter)
			v.tags, v.tagsKnown = searchVideoTags(item.Tags)
			v.owner = (publisherMetadata{ID: item.ChannelID}).publisher("channel").videos
			if v.owner == "" {
				v.owner = (publisherMetadata{ID: item.UserID}).publisher("user").videos
			}
			p.items = append(p.items, v)
		} else {
			p.items = append(p.items, unavailableVideo())
		}
	}
	return p, nil
}

type apiVideo struct {
	ID, Title string
	Duration  *int
	Count     struct {
		View, Comment *int
		Like, Mylist  *int
	}
	RegisteredAt, LastCommentTime string
	Owner                         publisherMetadata
	Tag, Tags                     json.RawMessage
	Thumbnail                     struct{ URL, MiddleURL, ListingURL string }
	RequireSensitiveMasking       bool
}

func (v *apiVideo) thumbnailURL() string {
	if !v.RequireSensitiveMasking {
		for _, raw := range [...]string{v.Thumbnail.ListingURL, v.Thumbnail.MiddleURL, v.Thumbnail.URL} {
			if target := normalizeThumbnailURL(raw); target != "" {
				return target
			}
		}
	}
	return ""
}

func (v *apiVideo) card() (card, bool) {
	x, ok := makeOptionalVideo(strings.ToLower(v.ID), v.Title, v.Duration, v.Count.View, v.Count.Comment)
	if !ok {
		return card{}, false
	}
	x.thumbnail = v.thumbnailURL()
	x.setSearchMetrics(v.RegisteredAt, v.LastCommentTime, v.Count.Like, v.Count.Mylist)
	x.masked = v.RequireSensitiveMasking
	p := v.Owner.publisher(v.Owner.OwnerType)
	x.owner, x.ownerName = p.videos, p.name
	x.tags, x.tagsKnown = searchVideoTags(v.Tags)
	if len(x.tags) == 0 {
		if tags, known := searchVideoTags(v.Tag); known {
			x.tags, x.tagsKnown = tags, true
		}
	}
	return x, ok
}

func (c catalog) list(ctx context.Context, r screenRoute) (catalogPage, error) {
	private := r.ownList()
	directory := r.kind == screenUserLists || r.kind == screenOwnLists
	var path, title string
	switch r.kind {
	case screenUser:
		path, title = "/v3/users/"+r.key+"/videos", "投稿動画"
	case screenUserLists:
		path, title = "/v1/users/"+r.key+"/mylists", "公開マイリスト"
	case screenOwnLists:
		path, title = "/v1/users/me/mylists", "自分のマイリスト"
	case screenOwnList:
		path, title = "/v1/users/me/mylists/"+r.key, "マイリスト"
	default:
		path, title = "/v2/mylists/"+r.key, "マイリスト"
	}
	p := catalogPage{title: title}
	switch r.kind {
	case screenUser:
		p.emptyNotice = "公開されている投稿動画はありません。"
	case screenUserLists:
		p.emptyNotice = "公開されているマイリストはありません。"
	case screenOwnLists:
		p.emptyNotice = "自分のマイリストはありません。公式ページから作成できます。"
	default:
		p.emptyNotice = "このマイリストに表示できる動画はありません。"
	}
	if r.page > 0 {
		p.emptyNotice = "このページに表示できる項目はありません。前のページに戻ってください。"
	}
	limit := pageSize
	switch r.kind {
	case screenUser:
		limit = userVideoPageSize
	case screenList:
		limit = publicMylistPageSize
	}
	query := url.Values{
		"page": {strconv.Itoa(r.page + 1)}, "pageSize": {strconv.Itoa(limit)},
	}
	if r.kind == screenUser {
		// Match the desktop posting list's default page size and ordering.
		query.Set("q", "")
		query.Set("sortKey", "registeredAt")
		query.Set("sortOrder", "desc")
		query.Set("_language", "ja-jp")
		query.Set("sensitiveContents", "mask")
		query.Set("selectContentType", "long")
	} else if r.kind == screenList {
		// Omitting sortKey and sortOrder uses the list owner's default, as in the official page.
		query.Set("sensitiveContents", "mask")
	} else if directory {
		query.Set("sampleItemCount", "1")
		query.Set("sensitiveContents", "mask")
	}
	data, err := c.request(ctx, apiHost, path, query, private)
	if err != nil {
		return p, err
	}
	type row struct {
		WatchID          string
		Essential, Video apiVideo
	}
	var response struct {
		Meta struct{ Status int }
		Data json.RawMessage
	}
	if err := json.Unmarshal(data, &response); err != nil {
		var syntax *json.SyntaxError
		if errors.As(err, &syntax) {
			return p, listEnvelopeSyntax
		}
		return p, listEnvelopeShape
	}
	status := response.Meta.Status
	if status < 100 || status > 599 {
		return p, listEnvelopeStatus
	}
	if private {
		if status == http.StatusUnauthorized {
			return p, errSignIn
		}
		if status == http.StatusForbidden {
			return p, errAccessDenied
		}
	}
	if status != http.StatusOK {
		return p, catalogListAPIStatus(status)
	}
	if len(response.Data) == 0 {
		return p, listDataMissing
	}
	result, err := decodeJSON[*struct {
		TotalCount *int
		HasNext    *bool
		Items      []row
		Mylists    []struct {
			ID          int64
			Name        string
			IsPublic    bool
			ItemsCount  int
			SampleItems []row
		}
		Mylist *struct {
			Name, Description string
			TotalItemCount    *int
			HasNext           *bool
			Items             []row
		}
	}](response.Data)
	if err != nil {
		return p, listDataShape
	}
	if result == nil {
		return p, listDataMissing
	}
	if directory {
		if result.Mylists == nil {
			return p, listContentsMissing
		}
		p.more = hasMoreTotal(result.HasNext, r.page, result.TotalCount, limit)
		p.items = make([]card, 0, len(result.Mylists))
		for _, list := range result.Mylists {
			id := strconv.FormatInt(list.ID, 10)
			if !numeric(id, 12) || !private && !list.IsPublic {
				continue
			}
			link := home + "mylist/" + id
			if private {
				link = mylists + "#/" + id
			}
			label := "公開"
			if !list.IsPublic {
				label = "非公開"
			}
			item := card{link: link, title: list.Name, summary: fmt.Sprintf("%s  ·  %d 件", label, list.ItemsCount)}
			maskedSample := false
			for _, sample := range list.SampleItems {
				maskedSample = maskedSample || sample.Video.RequireSensitiveMasking
				if item.thumbnail = sample.Video.thumbnailURL(); item.thumbnail != "" {
					break
				}
			}
			item.masked = item.thumbnail == "" && maskedSample
			p.items = append(p.items, item)
		}
		return p, nil
	}
	rows := result.Items
	hasNext := result.HasNext
	if r.kind == screenUser {
		p.total = result.TotalCount
	} else if m := result.Mylist; m != nil {
		if m.Name != "" {
			p.title = m.Name
		}
		p.summary, p.links, p.description = plainDescription(m.Description)
		p.total, hasNext, rows = m.TotalItemCount, m.HasNext, m.Items
	} else {
		return p, listContentsMissing
	}
	p.snapshotVideoMetadata = !private
	p.collectionPaginationKnown = hasNext != nil || p.total != nil
	p.more = hasMoreTotal(hasNext, r.page, p.total, limit)
	p.rawCount = len(rows)
	p.items = make([]card, 0, len(rows))
	for i := range rows {
		item := &rows[i]
		v := &item.Video
		if r.kind == screenUser {
			v = &item.Essential
		}
		if v.ID == "" && v.Title != "" {
			v.ID = item.WatchID
		}
		if x, ok := v.card(); ok {
			if r.kind == screenUser && p.title == title && x.ownerName != "" {
				p.title = x.ownerName + " の投稿動画"
				p.publisher = v.Owner.publisher("user")
			}
			p.items = append(p.items, x)
		} else {
			p.items = append(p.items, unavailableVideo())
		}
	}
	return p, nil
}

func hasMoreTotal(flag *bool, page int, total *int, pageSize int) bool {
	count := 0
	if total != nil {
		count = *total
	}
	return hasMore(flag, page, count, pageSize)
}

func hasMore(flag *bool, page, total, pageSize int) bool {
	if flag != nil {
		return *flag
	}
	return (page+1)*pageSize < total
}

func (c catalog) video(ctx context.Context, r screenRoute) (catalogPage, error) {
	p := catalogPage{title: r.key}
	data, err := c.request(ctx, "ext.nicovideo.jp", "/api/getthumbinfo/"+r.key, nil, false)
	if err != nil {
		return p, err
	}
	var result struct {
		Status string `xml:"status,attr"`
		Thumb  struct {
			ID            string `xml:"video_id"`
			Title         string `xml:"title"`
			Length        string `xml:"length"`
			FirstRetrieve string `xml:"first_retrieve"`
			ViewCounter   string `xml:"view_counter"`
			CommentNum    string `xml:"comment_num"`
			Description   string `xml:"description"`
			UserID        string `xml:"user_id"`
			UserNickname  string `xml:"user_nickname"`
			ChannelID     string `xml:"ch_id"`
			ChannelName   string `xml:"ch_name"`
			Tags          []struct {
				Domain string   `xml:"domain,attr"`
				Items  []string `xml:"tag"`
			} `xml:"tags"`
		} `xml:"thumb"`
	}
	if err := xml.Unmarshal(data, &result); err != nil || result.Status != "ok" || result.Thumb.Title == "" {
		return p, errors.New("公開されている動画情報を取得できませんでした")
	}
	if id := result.Thumb.ID; id != "" && nicourl.IsVideoID(r.key) && !strings.EqualFold(id, r.key) {
		return p, errors.New("指定した動画と異なる動画情報を受け取りました")
	}
	// Unidentified responses can still be shown, but only retain a small,
	// explicitly matching public response for history navigation.
	if len(data) <= publicDetailHistoryLimit && result.Thumb.ID != "" && strings.EqualFold(result.Thumb.ID, r.key) {
		p.publicDetailAt = time.Now()
	}
	p.title = result.Thumb.Title
	p.details = videoDetails{duration: videoLength(result.Thumb.Length), posted: videoPostedDate(result.Thumb.FirstRetrieve), views: videoCount(result.Thumb.ViewCounter), comments: videoCount(result.Thumb.CommentNum)}
	for _, group := range result.Thumb.Tags {
		if group.Domain == "jp" || group.Domain == "" {
			p.tagsKnown = p.tagsKnown || len(group.Items) == 0
			for _, name := range group.Items {
				p.tags = addVideoTag(p.tags, name)
			}
		}
	}
	p.tagsKnown = p.tagsKnown || len(p.tags) != 0
	p.summary, p.links, p.description = plainDescription(result.Thumb.Description)
	if numeric(result.Thumb.UserID, 9) {
		p.publisher = publisherFor("user", result.Thumb.UserID, result.Thumb.UserNickname)
		p.author = p.publisher.name
		p.links = append([]card{{link: home + "user/" + result.Thumb.UserID + "/video", title: "投稿者の動画一覧"}, {link: home + "user/" + result.Thumb.UserID + "/mylist", title: "投稿者の公開マイリスト"}}, p.links...)
	} else if result.Thumb.ChannelID != "" || result.Thumb.ChannelName != "" {
		p.publisher = publisherFor("channel", result.Thumb.ChannelID, result.Thumb.ChannelName)
		p.author = p.publisher.name
		if p.publisher.videos != "" {
			p.links = append([]card{{link: p.publisher.videos, title: "チャンネルの投稿動画"}}, p.links...)
		}
	}
	return p, nil
}

func (c catalog) load(ctx context.Context, r screenRoute) (catalogPage, error) {
	switch r.kind {
	case screenSearch:
		return c.search(ctx, r)
	case screenUser, screenList, screenOwnList:
		if r.collectionQuery != "" {
			return c.filterCollection(ctx, r)
		}
		fallthrough
	case screenUserLists, screenOwnLists:
		return c.list(ctx, r)
	case screenVideo:
		return c.video(ctx, r)
	case screenUserSeries, screenSeries:
		return c.series(ctx, r)
	default:
		return catalogPage{}, nil
	}
}

func unavailableVideo() card {
	return card{title: "現在表示できない動画", summary: "動画を特定できないため開けません。"}
}

func makeOptionalVideo(id, title string, duration, views, comments *int) (card, bool) {
	if !watchSegment.MatchString(id) {
		return card{}, false
	}
	item := card{link: home + "watch/" + id, title: strings.TrimSpace(title)}
	if item.title == "" {
		item.title = id
	}
	count := func(value *int) string {
		if value == nil || *value < 0 {
			return ""
		}
		return strconv.Itoa(*value)
	}
	length := ""
	if duration != nil && *duration >= 0 {
		length = playback.FormatMinutes(*duration)
	}
	item.details = videoDetails{duration: length, views: count(views), comments: count(comments)}
	shown := func(value string) string {
		if value == "" {
			return "—"
		}
		return value
	}
	item.summary = shown(length) + "  ·  再生 " + shown(item.details.views) + "  ·  コメント " + shown(item.details.comments)
	return item, true
}
