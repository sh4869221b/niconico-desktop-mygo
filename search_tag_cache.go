package main

import (
	"slices"
	"strings"
	"time"
)

const (
	searchTagCacheLifetime = 5 * time.Minute
	searchTagCacheEntries  = 128
	searchTagCacheBytes    = 64 << 10
)

// Only the UI thread reads or changes the cache. Its tag slices are immutable
// and shared with the catalog pages that show them.
type searchTagCache struct {
	entries    []cachedSearchTags
	bytes      int
	generation uint64
}

type cachedSearchTags struct {
	id      string
	tags    []string
	expires time.Time
	bytes   int
}

func (c *searchTagCache) clear() {
	*c = searchTagCache{generation: c.generation + 1}
}

func (c *searchTagCache) apply(page catalogPage, now time.Time) catalogPage {
	c.expire(now)
	var rows []card
	for i, item := range page.items {
		if tags := c.tagsFor(missingSearchTagID(item)); len(tags) != 0 {
			if rows == nil {
				rows = slices.Clone(page.items)
			}
			rows[i].tags, rows[i].tagsKnown = tags, true
		}
	}
	if rows != nil {
		page.items, page.hasSnapshotTags = rows, true
	}
	return page
}

func (c *searchTagCache) remember(before, after catalogPage, now time.Time) {
	c.expire(now)
	for i, item := range before.items {
		id := missingSearchTagID(item)
		tags := after.items[i].tags
		if id == "" || len(tags) == 0 || c.tagsFor(id) != nil {
			continue
		}
		// Account for the strings and their backing slice on 64-bit builds.
		// Entry overhead is separately capped by the entry count.
		size := len(id) + 16*cap(tags)
		for _, tag := range tags {
			size += len(tag)
		}
		if size > searchTagCacheBytes {
			continue
		}
		for len(c.entries) >= searchTagCacheEntries || c.bytes+size > searchTagCacheBytes {
			c.discardOldest()
		}
		c.entries = append(c.entries, cachedSearchTags{
			id: strings.Clone(id), tags: tags, expires: now.Add(searchTagCacheLifetime), bytes: size,
		})
		c.bytes += size
	}
}

func (c *searchTagCache) tagsFor(id string) []string {
	if id != "" {
		for _, entry := range c.entries {
			if entry.id == id {
				return entry.tags
			}
		}
	}
	return nil
}

func (c *searchTagCache) expire(now time.Time) {
	for len(c.entries) != 0 && !now.Before(c.entries[0].expires) {
		c.discardOldest()
	}
}

func (c *searchTagCache) discardOldest() {
	c.bytes -= c.entries[0].bytes
	c.entries = slices.Delete(c.entries, 0, 1)
}
