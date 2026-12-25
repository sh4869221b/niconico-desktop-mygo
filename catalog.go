package main

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/sh4869221b/niconico-desktop-mygo/internal/nicourl"
	"github.com/sh4869221b/niconico-mygo-shared/playback"
)

const pageSize = 24
const publicDetailHistoryLimit = 64 << 10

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
			if target := nicourl.Thumbnail(raw); target != "" {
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
	return decodeVideoPage(data, r.key, time.Now())
}

func decodeVideoPage(data []byte, key string, now time.Time) (catalogPage, error) {
	p := catalogPage{title: key}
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
	if id := result.Thumb.ID; id != "" && nicourl.IsVideoID(key) && !strings.EqualFold(id, key) {
		return p, errors.New("指定した動画と異なる動画情報を受け取りました")
	}
	// Unidentified responses can still be shown, but only retain a small,
	// explicitly matching public response for history navigation.
	if len(data) <= publicDetailHistoryLimit && result.Thumb.ID != "" && strings.EqualFold(result.Thumb.ID, key) {
		p.publicDetailAt = now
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
