package main

import (
	"slices"
	"time"
)

type libraryRemoval struct {
	item       entry
	index      int
	history    bool
	next       string
	previous   string
	player     *playerWindow
	suppressed bool
	viewVisit  uint64
	viewAt     time.Time
}

func libraryDeleteLabel(e entry, history bool) string {
	kind := "登録"
	if history {
		kind = "視聴履歴"
	}
	name := e.Title
	if !history {
		name = effectiveSavedSearchTitle(e)
	}
	return name + "を" + kind + "から削除"
}

func (b *browser) remove(e entry) {
	if b.storeWarning != "" {
		b.reportStatus(b.storeWarning)
		return
	}
	history := b.history
	undo := &libraryRemoval{history: history}
	player := b.player
	var visit *time.Time
	if player != nil {
		visit = player.queuedHistoryVisit
		if history && player.previousViewKey == e.URL {
			// Capture before the library update clears the visible label.
			undo.viewVisit, undo.viewAt = player.previousViewVisit, player.previousViewAt
		}
	}
	capture := true
	b.mutateLibrary(func(data *library) bool {
		items := &data.Pins
		if history {
			items = &data.History
		}
		i := slices.IndexFunc(*items, func(x entry) bool { return x.URL == e.URL })
		if i < 0 {
			return false
		}
		if capture {
			undo.item, undo.index = (*items)[i], i
			undo.previous, undo.next = "", ""
			if i > 0 {
				undo.previous = (*items)[i-1].URL
			}
			if i+1 < len(*items) {
				undo.next = (*items)[i+1].URL
			}
		}
		*items = slices.Delete(*items, i, i+1)
		return true
	}, func(changed, saved bool) {
		// The synchronous fallback may replay this edit later.
		capture = false
		if history && player != nil && player == b.player && player.queuedHistoryVisit == visit {
			undo.player, undo.suppressed = player, player.historySuppressed[e.URL]
			if player.historySuppressed == nil {
				player.historySuppressed = make(map[string]bool)
			}
			player.historySuppressed[e.URL] = true
		}
		if !changed {
			return
		}
		b.undoRemoval = undo
		if saved {
			b.reportStatus(libraryDeleteLabel(undo.item, history) + "しました。")
		}
	})
}

func (b *browser) undoLibraryRemoval() {
	u := b.undoRemoval
	if u == nil || b.undoPending != nil {
		return
	}
	if b.storeWarning != "" {
		b.reportStatus(b.storeWarning)
		return
	}
	var full bool
	if b.mutateLibrary(func(data *library) bool {
		items, limit := &data.Pins, libraryPinLimit
		if u.history {
			items, limit = &data.History, libraryHistoryLimit
		}
		if slices.ContainsFunc(*items, func(x entry) bool { return x.URL == u.item.URL }) {
			full = false
			return false
		}
		full = len(*items) >= limit
		if full {
			return false
		}
		i := len(*items)
		if u.next != "" {
			i = slices.IndexFunc(*items, func(x entry) bool { return x.URL == u.next })
			if i < 0 && u.previous != "" {
				if previous := slices.IndexFunc(*items, func(x entry) bool { return x.URL == u.previous }); previous >= 0 {
					i = previous + 1
				}
			}
			if i < 0 {
				i = min(u.index, len(*items))
			}
		}
		*items = slices.Insert(*items, i, u.item)
		return true
	}, func(changed, saved bool) {
		b.undoPending = nil
		if full {
			if saved {
				b.reportStatus("件数が上限のため元に戻せません。")
			}
			return
		}
		if p := b.player; u.history && p != nil && p == u.player {
			if !u.suppressed {
				delete(p.historySuppressed, u.item.URL)
			}
			if changed && p.previousViewKey == u.item.URL && p.previousViewVisit == u.viewVisit &&
				p.previousViewAt.IsZero() && !u.viewAt.IsZero() {
				p.previousViewAt = u.viewAt
				if p.win != nil {
					p.win.Invalidate()
				}
			}
		}
		if b.undoRemoval == u {
			b.undoRemoval = nil
		}
		if saved {
			b.reportStatus(u.item.Title + "を元に戻しました。")
		}
	}) && b.librarySaves != nil {
		b.undoPending = u
	}
}
