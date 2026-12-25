package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/sh4869221b/niconico-desktop-mygo/internal/nicourl"
)

const (
	accountSearchPath  = "/v2/search/video"
	publicSearchMode   = "公開検索"
	signedInSearchMode = "ログイン検索"
	snapshotSearchMode = "スナップショット検索"
)

func accountSearchParameters(r screenRoute) url.Values {
	u, _ := url.Parse(r.link)
	key := "keyword"
	if strings.HasPrefix(u.Path, "/tag/") {
		key = "tag"
	}
	sort, ascending := r.searchSort()
	order := "desc"
	if sort.snapshotKey == "" {
		order = "none"
	} else if ascending {
		order = "asc"
	}
	return url.Values{
		key: {r.key}, "pageSize": {strconv.Itoa(searchPageSize)}, "page": {strconv.Itoa(r.page + 1)},
		"sortKey": {sort.apiKey}, "sortOrder": {order}, "channelVideoListingStatus": {"included"},
		"selectContentType": {"long"}, "sensitiveContents": {"mask"}, "_language": {"ja-jp"},
	}
}

func (c catalog) accountSearch(ctx context.Context, r screenRoute, private bool) (catalogPage, error) {
	p := catalogPage{title: r.key}
	data, err := c.request(ctx, apiHost, accountSearchPath, accountSearchParameters(r), private)
	if err != nil {
		return p, err
	}
	return p.decodeAccountPage(data, r.page, private)
}

func (p catalogPage) decodeAccountPage(data []byte, page int, private bool) (catalogPage, error) {
	result, err := decodeJSON[struct {
		Meta struct{ Status int }
		Data struct {
			TotalCount *int
			HasNext    *bool
			Items      []apiVideo
		}
	}](data)
	if err != nil {
		return p, err
	}
	if private && result.Meta.Status == 403 {
		return p, errAccessDenied
	}
	if private && result.Meta.Status == 401 {
		return p, errSignIn
	}
	if result.Meta.Status != 200 || result.Data.Items == nil {
		return p, errors.New("検索結果を取得できませんでした")
	}
	p.searchMode = publicSearchMode
	if private {
		p.searchMode = signedInSearchMode
	}
	p.prepareSearchRows(page, result.Data.TotalCount, result.Data.HasNext, len(result.Data.Items))
	for i := range result.Data.Items {
		if item, ok := result.Data.Items[i].card(); ok {
			p.items = append(p.items, item)
		} else {
			p.items = append(p.items, unavailableVideo())
		}
	}
	return p, nil
}

// Server pagination counts all rows, including unavailable videos. Preserve
// an explicit HasNext flag and the per-source upper bound.
func (p *catalogPage) prepareSearchRows(page int, total *int, hasNext *bool, count int) {
	p.total, p.rawCount = total, count
	more := total != nil || count == searchPageSize
	if hasNext != nil {
		more = *hasNext
	}
	p.more = more && page < p.lastSearchPage()
	p.items = make([]card, 0, count)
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
	p := catalogPage{title: r.key, searchMode: snapshotSearchMode}
	if err != nil {
		return p, err
	}
	return p.decodeSnapshotPage(data, r.page)
}

func (p catalogPage) decodeSnapshotPage(data []byte, page int) (catalogPage, error) {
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
	p.prepareSearchRows(page, result.Meta.TotalCount, nil, len(result.Data))
	for _, item := range result.Data {
		if v, ok := makeOptionalVideo(item.ContentID, item.Title, item.LengthSeconds, item.ViewCounter, item.CommentCounter); ok {
			v.thumbnail = nicourl.Thumbnail(item.ThumbnailURL)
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
