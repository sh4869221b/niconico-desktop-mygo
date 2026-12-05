package main

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sh4869221b/niconico-desktop-mygo/internal/nicourl"
)

const publicSearchMode = "公開検索"
const signedInSearchMode = "ログイン検索"
const snapshotTagTimeout = 2 * time.Second
const snapshotVideoBatchSize = 100

// Both regular search modes keep their original results. This only adds tags
// returned by the anonymous public index, never repeats the user's query.
func supportsSearchTagBatch(mode string) bool {
	return mode == publicSearchMode || mode == signedInSearchMode
}

var errSearchTagDeparture = errors.New("left search page")

type searchTagOutcome uint8

const (
	searchTagsUnchanged searchTagOutcome = iota
	searchTagsUpdated
	searchTagsInterrupted
)

type searchTagLookup struct {
	cancel        context.CancelCauseFunc
	tagGeneration uint64
	resumed       bool
	interrupted   bool
}

func (b *browser) cancelSearchTagLookup(cause error) {
	if job := b.activeSearchTagLookup; job != nil {
		b.activeSearchTagLookup = nil
		job.cancel(cause)
	}
}

func (b *browser) resumeSearchTagLookup(visit *catalogVisit) {
	if job := visit.searchTags; !b.closed && job != nil && job.interrupted && !job.resumed {
		if visit.page.searchMode == signedInSearchMode && job.tagGeneration != b.searchTagCache.generation {
			visit.searchTags = nil
		} else {
			b.startSearchTagLookup(visit, true)
		}
	}
}

func (b *browser) startSearchTagLookup(visit *catalogVisit, resumed bool) {
	ctx, cancel := context.WithCancelCause(context.Background())
	job := &searchTagLookup{cancel: cancel, resumed: resumed, tagGeneration: b.searchTagCache.generation}
	epoch, page := b.epoch, visit.page
	signedIn := page.searchMode == signedInSearchMode
	visit.searchTags, b.activeSearchTagLookup = job, job
	go func() {
		defer cancel(nil)
		result, outcome := b.catalog.enrichPublicSearchTags(ctx, page)
		b.onCatalogMain(func() {
			if b.activeSearchTagLookup == job {
				b.activeSearchTagLookup = nil
			}
			if visit.searchTags != job {
				return
			}
			visit.searchTags = nil
			if signedIn && job.tagGeneration != b.searchTagCache.generation {
				return
			}
			if outcome == searchTagsUpdated && b.applySearchTagUpdate(epoch, result) {
				if signedIn {
					b.searchTagCache.remember(page, result, time.Now())
				}
				if b.win != nil {
					b.win.Invalidate()
				}
			}
			if outcome == searchTagsInterrupted && !job.resumed {
				job.interrupted, visit.searchTags = true, job
				// Back may have restored the cached rows while cancellation was
				// still in flight. Wait for the first lookup to exit before retrying.
				if !b.closed && !b.official && !b.busy && b.index >= 0 && b.nativeVisit() == visit {
					b.resumeSearchTagLookup(visit)
				}
			}
		})
	}()
}

func snapshotID(item card) string {
	if item.masked {
		return ""
	}
	id, ok := strings.CutPrefix(item.link, home+"watch/")
	if !ok || !nicourl.IsVideoID(id) || !watchSegment.MatchString(id) {
		return ""
	}
	return id
}

func missingSearchTagID(item card) string {
	if item.tagsKnown {
		return ""
	}
	return snapshotID(item)
}

func (page catalogPage) missingSnapshotID(item card) string {
	if page.snapshotVideoMetadata && item.sortMetrics["f"] == "" {
		return snapshotID(item)
	}
	return missingSearchTagID(item)
}

func (page catalogPage) supportsSnapshotLookup() bool {
	return page.snapshotVideoMetadata || supportsSearchTagBatch(page.searchMode)
}

// Fills missing metadata from the anonymous public index without repeating
// the user's query, replacing the original rows, or sending cookies.
// Collection reads are bounded to one request (up to 100 IDs); ordinary search
// keeps its existing single 32-ID, tags-only request.
func (c catalog) enrichPublicSearchTags(ctx context.Context, page catalogPage) (catalogPage, searchTagOutcome) {
	if !page.supportsSnapshotLookup() || ctx.Err() != nil {
		if context.Cause(ctx) == errSearchTagDeparture {
			return page, searchTagsInterrupted
		}
		return page, searchTagsUnchanged
	}
	fields, limit := "contentId,tags", searchPageSize
	if page.snapshotVideoMetadata {
		fields, limit = "contentId,tags,startTime", snapshotVideoBatchSize
	}
	params := url.Values{
		"q": {""}, "fields": {fields}, "_sort": {"-startTime"},
		"_context": {"NiconicoDesktopMyGo"},
	}
	requested := make(map[string]bool)
	for _, item := range page.items {
		if id := page.missingSnapshotID(item); id != "" && !requested[id] {
			params.Set("filters[contentId]["+strconv.Itoa(len(requested))+"]", id)
			requested[id] = true
			if len(requested) == limit {
				break
			}
		}
	}
	if len(requested) == 0 {
		return page, searchTagsUnchanged
	}
	params.Set("_limit", strconv.Itoa(len(requested)))

	ctx, cancel := context.WithTimeout(ctx, snapshotTagTimeout)
	defer cancel()
	data, err := c.request(ctx, snapshotHost, snapshotSearchPath, params, false)
	if err != nil {
		if errors.Is(err, context.Canceled) && context.Cause(ctx) == errSearchTagDeparture {
			return page, searchTagsInterrupted
		}
		return page, searchTagsUnchanged
	}
	result, err := decodeJSON[struct {
		Meta struct {
			Status     int
			TotalCount *int
		}
		Data []struct {
			ContentID, StartTime string
			Tags                 json.RawMessage
		}
	}](data)
	if err != nil || result.Meta.Status != 200 || len(result.Data) > len(requested) ||
		result.Meta.TotalCount != nil && *result.Meta.TotalCount > len(requested) {
		return page, searchTagsUnchanged
	}

	type metadata struct {
		tags   []string
		posted string
	}
	byID := make(map[string]metadata)
	for _, row := range result.Data {
		id := row.ContentID
		if !requested[id] {
			continue
		}
		if _, seen := byID[id]; seen {
			byID[id] = metadata{}
			continue
		}
		// An empty or missing value in a dated index cannot establish that the
		// live video has no tags now. Leave that row in the unknown state.
		tags, _ := searchVideoTags(row.Tags)
		if page.searchMode == signedInSearchMode {
			// Packed tag strings can be substrings of a much larger JSON
			// value. Keep only the backing bytes the tags actually need.
			for i, tag := range tags {
				tags[i] = strings.Clone(tag)
			}
		}
		byID[id] = metadata{tags, row.StartTime}
	}
	var updatedItems []card
	var addedTags, addedPosted bool
	for i, item := range page.items {
		md := byID[page.missingSnapshotID(item)]
		addTags := !item.tagsKnown && len(md.tags) != 0
		var posted string
		if page.snapshotVideoMetadata && item.sortMetrics["f"] == "" {
			posted = catalogDateTime(md.posted)
		}
		if !addTags && posted == "" {
			continue
		}
		if updatedItems == nil {
			updatedItems = slices.Clone(page.items)
		}
		row := &updatedItems[i]
		if addTags {
			row.tags, row.tagsKnown = md.tags, true
			addedTags = true
		}
		if posted != "" {
			row.sortMetrics = maps.Clone(item.sortMetrics)
			if row.sortMetrics == nil {
				row.sortMetrics = make(map[string]string, 1)
			}
			row.sortMetrics["f"] = posted
			row.details.posted = videoPostedDate(md.posted)
			addedPosted = true
		}
	}
	if updatedItems == nil {
		return page, searchTagsUnchanged
	}
	if ctx.Err() != nil {
		if context.Cause(ctx) == errSearchTagDeparture {
			return page, searchTagsInterrupted
		}
		return page, searchTagsUnchanged
	}
	page.items = updatedItems
	page.hasSnapshotTags = page.hasSnapshotTags || addedTags
	page.hasSnapshotPosted = page.hasSnapshotPosted || addedPosted
	return page, searchTagsUpdated
}
