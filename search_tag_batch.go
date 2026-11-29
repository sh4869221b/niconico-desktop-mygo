package main

import (
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const publicSearchMode = "公開検索"
const snapshotTagTimeout = 2 * time.Second

func missingSearchTagID(item card) string {
	if item.tagsKnown || item.masked {
		return ""
	}
	id, ok := strings.CutPrefix(item.link, home+"watch/")
	if !ok || !videoID.MatchString(id) || !watchSegment.MatchString(id) {
		return ""
	}
	return id
}

// enrichPublicSearchTags looks up only the missing tags for a successful guest
// search. Snapshot's q= and OR filters match the supplied public content IDs;
// they do not repeat the user's search. Keep the live page's order and metadata.
func (c catalog) enrichPublicSearchTags(ctx context.Context, page catalogPage) (catalogPage, bool) {
	if page.searchMode != publicSearchMode || ctx.Err() != nil {
		return page, false
	}
	params := url.Values{
		"q": {""}, "fields": {"contentId,tags"}, "_sort": {"-startTime"},
		"_context": {"NiconicoDesktopMyGo"},
	}
	requested := make(map[string]bool)
	for _, item := range page.items {
		if id := missingSearchTagID(item); id != "" && !requested[id] {
			params.Set("filters[contentId]["+strconv.Itoa(len(requested))+"]", id)
			requested[id] = true
			if len(requested) == searchPageSize {
				break
			}
		}
	}
	if len(requested) == 0 {
		return page, false
	}
	params.Set("_limit", strconv.Itoa(len(requested)))

	ctx, cancel := context.WithTimeout(ctx, snapshotTagTimeout)
	defer cancel()
	data, err := c.request(ctx, snapshotHost, snapshotSearchPath, params, false)
	if err != nil {
		return page, false
	}
	result, err := decodeJSON[struct {
		Meta struct {
			Status     int
			TotalCount *int
		}
		Data []struct {
			ContentID string
			Tags      json.RawMessage
		}
	}](data)
	if err != nil || result.Meta.Status != 200 || len(result.Data) > len(requested) ||
		result.Meta.TotalCount != nil && *result.Meta.TotalCount > len(requested) || ctx.Err() != nil {
		return page, false
	}

	tagsByID := make(map[string][]string)
	for _, row := range result.Data {
		id := row.ContentID
		if !requested[id] {
			continue
		}
		if _, seen := tagsByID[id]; seen {
			tagsByID[id] = nil
			continue
		}
		// An empty or missing value in a dated index cannot establish that the
		// live video has no tags now. Leave that row in the unknown state.
		tagsByID[id], _ = searchVideoTags(row.Tags)
	}
	var updatedItems []card
	for i, item := range page.items {
		if tags := tagsByID[missingSearchTagID(item)]; len(tags) != 0 {
			if updatedItems == nil {
				updatedItems = slices.Clone(page.items)
			}
			updatedItems[i].tags, updatedItems[i].tagsKnown = tags, true
		}
	}
	if updatedItems == nil {
		return page, false
	}
	page.items, page.hasSnapshotTags = updatedItems, true
	return page, true
}

// Publish the search page before starting the optional lookup so that a slow
// Snapshot response does not delay the results or pagination controls.
func (c catalog) loadNativePage(ctx context.Context, route screenRoute, publish func(catalogPage, error), publishTags func(catalogPage)) {
	page, err := c.load(ctx, route)
	publish(page, err)
	if err == nil && route.kind == screenSearch {
		if updated, ok := c.enrichPublicSearchTags(ctx, page); ok {
			publishTags(updated)
		}
	}
}
