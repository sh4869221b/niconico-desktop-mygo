package main

import (
	"context"
	"encoding/json"
	"errors"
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
				b.win.Invalidate()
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

func missingSearchTagID(item card) string {
	if item.tagsKnown || item.masked {
		return ""
	}
	id, ok := strings.CutPrefix(item.link, home+"watch/")
	if !ok || !nicourl.IsVideoID(id) || !watchSegment.MatchString(id) {
		return ""
	}
	return id
}

// enrichPublicSearchTags looks up only the missing tags for a successful regular
// search. Snapshot's q= and OR filters match the supplied public content IDs;
// they do not repeat the user's search. Keep the live page's order and metadata.
func (c catalog) enrichPublicSearchTags(ctx context.Context, page catalogPage) (catalogPage, searchTagOutcome) {
	if !supportsSearchTagBatch(page.searchMode) || ctx.Err() != nil {
		if context.Cause(ctx) == errSearchTagDeparture {
			return page, searchTagsInterrupted
		}
		return page, searchTagsUnchanged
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
			ContentID string
			Tags      json.RawMessage
		}
	}](data)
	if err != nil || result.Meta.Status != 200 || len(result.Data) > len(requested) ||
		result.Meta.TotalCount != nil && *result.Meta.TotalCount > len(requested) {
		return page, searchTagsUnchanged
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
		tags, _ := searchVideoTags(row.Tags)
		if page.searchMode == signedInSearchMode {
			// Packed tag strings can be substrings of a much larger JSON
			// value. Keep only the backing bytes the tags actually need.
			for i, tag := range tags {
				tags[i] = strings.Clone(tag)
			}
		}
		tagsByID[id] = tags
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
		return page, searchTagsUnchanged
	}
	if ctx.Err() != nil {
		if context.Cause(ctx) == errSearchTagDeparture {
			return page, searchTagsInterrupted
		}
		return page, searchTagsUnchanged
	}
	page.items, page.hasSnapshotTags = updatedItems, true
	return page, searchTagsUpdated
}
