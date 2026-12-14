package main

func validSearchPreference(pref *searchSortPreference) *searchSortPreference {
	if pref == nil {
		return nil
	}
	sort, ok := findSearchSort(pref.Sort)
	if !ok {
		return nil
	}
	return &searchSortPreference{Sort: sort.urlKey, Ascending: sort.snapshotKey != "" && pref.Ascending}
}

// A pin retains its original identity, page, and explicit saved URL. Only a
// deliberate sort change made while visiting that pin adds a local override.
func (b *browser) savedSearchEntry(item entry) entry {
	if pref, ok := b.pendingSearchOrders[item.URL]; ok {
		item.SearchOrder = pref
	}
	return item
}

func (b *browser) savedSearchURL(item entry) string {
	return b.savedSearchEntry(item).openURL()
}

func (b *browser) rememberSavedSearchSort(pin string, sort searchOrdering, ascending bool) {
	if pin == "" || b.storeWarning != "" {
		return
	}
	pref := searchSortPreference{Sort: sort.urlKey, Ascending: sort.snapshotKey != "" && ascending}
	if b.pendingSearchOrders == nil {
		b.pendingSearchOrders = make(map[string]*searchSortPreference)
	}
	previous, hadPrevious := b.pendingSearchOrders[pin]
	// Each request owns a distinct identity, even for an A → B → A sequence.
	pending := &pref
	b.pendingSearchOrders[pin] = pending
	accepted := b.mutateLibrary(func(data *library) bool {
		for i := range data.Pins {
			item := &data.Pins[i]
			if item.URL != pin {
				continue
			}
			r := routeFor(item.baseOpenURL())
			if r.kind != screenSearch || r.officialBrowse {
				continue
			}
			if current := validSearchPreference(item.SearchOrder); current != nil && *current == pref {
				return false
			}
			copy := pref
			item.SearchOrder = &copy
			return true
		}
		return false
	}, func(_, saved bool) {
		if saved && b.pendingSearchOrders[pin] == pending {
			delete(b.pendingSearchOrders, pin)
		}
	})
	if !accepted {
		if hadPrevious {
			b.pendingSearchOrders[pin] = previous
		} else {
			delete(b.pendingSearchOrders, pin)
		}
	}
}
