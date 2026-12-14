package main

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sh4869221b/niconico-desktop-mygo/internal/nicourl"
)

func addVideoTag(tags []string, name string) []string {
	if len(tags) < 24 && !slices.Contains(tags, name) && nicourl.ValidSearchTerm(name) {
		return append(tags, name)
	}
	return tags
}

// The boolean distinguishes an explicit empty list from missing or unreadable metadata.
func searchVideoTags(raw json.RawMessage) ([]string, bool) {
	raw = bytes.TrimLeft(raw, " \t\r\n")
	if len(raw) == 0 {
		return nil, false
	}
	var tags []string
	var items []json.RawMessage
	switch raw[0] {
	case '"':
		var packed string
		if json.Unmarshal(raw, &packed) != nil {
			return nil, false
		}
		for name := range strings.SplitSeq(packed, " ") {
			tags = addVideoTag(tags, name)
			if len(tags) == 24 {
				break
			}
		}
		return tags, len(tags) != 0 || packed == ""
	case '[':
		if json.Unmarshal(raw, &items) != nil {
			return nil, false
		}
	case '{':
		var container struct{ Items []json.RawMessage }
		if json.Unmarshal(raw, &container) != nil {
			return nil, false
		}
		items = container.Items
	default:
		return nil, false
	}
	for _, item := range items {
		var name string
		switch item[0] {
		case '"':
			if json.Unmarshal(item, &name) != nil {
				continue
			}
		case '{':
			var tag struct{ Name string }
			if json.Unmarshal(item, &tag) != nil {
				continue
			}
			name = tag.Name
		default:
			continue
		}
		tags = addVideoTag(tags, name)
		if len(tags) == 24 {
			break
		}
	}
	return tags, len(tags) != 0 || items != nil && len(items) == 0
}

func playbackDetails(ctx context.Context, c catalog, route screenRoute, watch watchData) ([]string, videoPublisher, error) {
	publisher := watch.Channel.publisher("channel")
	if publisher == (videoPublisher{}) {
		publisher = watch.Owner.publisher("user")
	}
	metadata := watch.Tag
	if metadata == nil || metadata.Items == nil {
		metadata = watch.Tags
	}
	var tags []string
	needsTags := metadata == nil || metadata.Items == nil
	if !needsTags {
		for _, item := range metadata.Items {
			tags = addVideoTag(tags, item.Name)
		}
	}
	if needsTags || publisher.videos == "" || publisher.name == "" {
		p, err := c.video(ctx, route)
		if publisher == (videoPublisher{}) {
			publisher = p.publisher
		} else if publisher.videos == p.publisher.videos && publisher.name == "" {
			publisher.name = p.publisher.name
		}
		if needsTags {
			return p.tags, publisher, err
		}
	}
	return tags, publisher, nil
}

func (b *browser) drawVideoTags(tags []string, notice string) {
	if len(tags) == 0 {
		ui.Text(notice).Style(s.TextColor(s.Palette.TextMuted))
		return
	}
	ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(5)).Children(func() {
		for _, tag := range tags {
			// TODO(mygo 1.0): metadataButton no longer takes a context: give the key to the element it makes with .Key
			metadataButton(tag, "タグ検索 "+tag, 240).OnClick(func() {
				b.browseInMain(nicourl.Search(tag, true))
			})
		}
	})
}

func metadataButton(text, label string, width float32) ui.Element {
	return ui.Button("").Label(label).Tooltip(text).Style(s.MaxWidth(width), s.MinWidth(0)).Children(func() {
		ui.Text(text).Style(s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
	})
}
