package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

const userVideoPageSize = 100
const publicMylistPageSize = 100

var errCatalogListFormat = errors.New("一覧の応答形式を確認できませんでした")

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

func (c catalog) list(ctx context.Context, r screenRoute) (catalogPage, error) {
	p := newListPage(r)
	path, query := r.listRequest()
	data, err := c.request(ctx, apiHost, path, query, r.ownList())
	if err != nil {
		return p, err
	}
	result, err := decodeListResponse(data, r.ownList())
	if err != nil {
		return p, err
	}
	err = p.applyList(r, result)
	return p, err
}

func (r screenRoute) listDirectory() bool {
	return r.kind == screenUserLists || r.kind == screenOwnLists
}

func (r screenRoute) listPageSize() int {
	switch r.kind {
	case screenUser:
		return userVideoPageSize
	case screenList:
		return publicMylistPageSize
	default:
		return pageSize
	}
}

func (r screenRoute) listRequest() (string, url.Values) {
	var path string
	switch r.kind {
	case screenUser:
		path = "/v3/users/" + r.key + "/videos"
	case screenUserLists:
		path = "/v1/users/" + r.key + "/mylists"
	case screenOwnLists:
		path = "/v1/users/me/mylists"
	case screenOwnList:
		path = "/v1/users/me/mylists/" + r.key
	default:
		path = "/v2/mylists/" + r.key
	}
	query := url.Values{
		"page": {strconv.Itoa(r.page + 1)}, "pageSize": {strconv.Itoa(r.listPageSize())},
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
	} else if r.listDirectory() {
		query.Set("sampleItemCount", "1")
		query.Set("sensitiveContents", "mask")
	}
	return path, query
}

func newListPage(r screenRoute) catalogPage {
	p := catalogPage{title: "マイリスト"}
	switch r.kind {
	case screenUser:
		p.title, p.emptyNotice = "投稿動画", "公開されている投稿動画はありません。"
	case screenUserLists:
		p.title, p.emptyNotice = "公開マイリスト", "公開されているマイリストはありません。"
	case screenOwnLists:
		p.title, p.emptyNotice = "自分のマイリスト", "自分のマイリストはありません。公式ページから作成できます。"
	default:
		p.emptyNotice = "このマイリストに表示できる動画はありません。"
	}
	if r.page > 0 {
		p.emptyNotice = "このページに表示できる項目はありません。前のページに戻ってください。"
	}
	return p
}

type listRow struct {
	WatchID          string
	Essential, Video apiVideo
}

type listData struct {
	TotalCount *int
	HasNext    *bool
	Items      []listRow
	Mylists    []struct {
		ID          int64
		Name        string
		IsPublic    bool
		ItemsCount  int
		SampleItems []listRow
	}
	Mylist *struct {
		Name, Description string
		TotalItemCount    *int
		HasNext           *bool
		Items             []listRow
	}
}

func decodeListResponse(data []byte, private bool) (*listData, error) {
	var response struct {
		Meta struct{ Status int }
		Data json.RawMessage
	}
	if err := json.Unmarshal(data, &response); err != nil {
		var syntax *json.SyntaxError
		if errors.As(err, &syntax) {
			return nil, listEnvelopeSyntax
		}
		return nil, listEnvelopeShape
	}
	status := response.Meta.Status
	if status < 100 || status > 599 {
		return nil, listEnvelopeStatus
	}
	if private {
		if status == http.StatusUnauthorized {
			return nil, errSignIn
		}
		if status == http.StatusForbidden {
			return nil, errAccessDenied
		}
	}
	if status != http.StatusOK {
		return nil, catalogListAPIStatus(status)
	}
	if len(response.Data) == 0 {
		return nil, listDataMissing
	}
	result, err := decodeJSON[*listData](response.Data)
	if err != nil {
		return nil, listDataShape
	}
	if result == nil {
		return nil, listDataMissing
	}
	return result, nil
}

func (p *catalogPage) applyList(r screenRoute, result *listData) error {
	if r.listDirectory() {
		return p.applyDirectory(r, result)
	}
	title := p.title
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
		return listContentsMissing
	}
	p.snapshotVideoMetadata = !r.ownList()
	p.collectionPaginationKnown = hasNext != nil || p.total != nil
	p.more = hasMoreTotal(hasNext, r.page, p.total, r.listPageSize())
	p.rawCount = len(rows)
	p.items = make([]card, 0, len(rows))
	for i := range rows {
		item := &rows[i]
		v := &item.Video
		if r.kind == screenUser {
			v = &item.Essential
		}
		if v.ID == "" && v.Title != "" {
			fallback := *v
			fallback.ID = item.WatchID
			v = &fallback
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
	return nil
}

func (p *catalogPage) applyDirectory(r screenRoute, result *listData) error {
	private, limit := r.ownList(), r.listPageSize()
	if result.Mylists == nil {
		return listContentsMissing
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
	return nil
}
