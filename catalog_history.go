package main

import (
	"time"

	"github.com/egoist/mygo/ui"
)

const publicDetailHistoryTTL = 30 * time.Second

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
type catalogVisit struct {
	filter                    collectionFilterControls
	page                      catalogPage
	hasPage                   bool
	searchTags                *searchTagLookup
	searchPin                 string
	list                      *ui.ListElement[catalogListRow, catalogRowKey]
	listScroll                *ui.ScrollState
	focusLink                 string
	restoreFocus, revealFocus bool
	revealUpdatedTitle        bool
	focusedTitle              ui.Element
	focusedLink               string
	keyedItems                []card
	rowKeys                   []catalogRowKey
}

func (b *browser) nativeVisit() *catalogVisit {
	if missing := len(b.navigation) - len(b.nativeVisits); missing > 0 {
		b.nativeVisits = append(b.nativeVisits, make([]*catalogVisit, missing)...)
	}
	if b.nativeVisits[b.index] == nil {
		b.nativeVisits[b.index] = &catalogVisit{}
	}
	return b.nativeVisits[b.index]
}

func (b *browser) presentNativeResult(p catalogPage, err error) {
	defer b.catalogChanged()
	b.result, b.resultErr, b.busy, b.status = p, err, false, p.searchMode
	if err != nil {
		return
	}
	v := b.nativeVisit()
	v.searchTags = nil
	if len(p.items) == 0 && p.publicDetailAt.IsZero() {
		v.dropPage()
		return
	}
	v.page, v.hasPage = p, true
	if len(p.items) > 0 {
		b.trimCatalogHistory(true)
	}
}

func (b *browser) trimCatalogHistory(includeLists bool) {
	// Keep nearby pages and their measured row heights. Older history
	// entries keep the selected video but reload the list when revisited.
	const radius = 4
	for i, visit := range b.nativeVisits {
		if visit != nil && visit.hasPage && (i < b.index-radius || i > b.index+radius) &&
			(includeLists || !visit.page.publicDetailAt.IsZero()) {
			visit.dropPage()
		}
	}
}

func (v *catalogVisit) dropPage() {
	// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
	v.page, v.hasPage, v.list, v.listScroll = catalogPage{}, false, nil, nil
	v.searchTags = nil
	v.keyedItems, v.rowKeys = nil, nil
	v.revealFocus = true
}

type catalogListRow struct {
	key   catalogRowKey
	index int
}

type catalogRowKey struct {
	link       string
	occurrence int
}

func (v *catalogVisit) keysFor(items []card, introRows int) []catalogRowKey {
	// Rows in a catalog response are immutable for its lifetime.
	if len(items) > 0 && len(v.rowKeys) == len(items)+introRows && len(v.keyedItems) == len(items) && &v.keyedItems[0] == &items[0] {
		return v.rowKeys
	}
	seen := make(map[string]int, len(items))
	keys := make([]catalogRowKey, len(items)+introRows)
	for i := range items {
		link := items[i].link
		occurrence := seen[link] + 1
		seen[link] = occurrence
		keys[i+introRows] = catalogRowKey{link, occurrence}
	}
	v.keyedItems, v.rowKeys = items, keys
	return keys
}
