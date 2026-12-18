package main

import (
	"fmt"

	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

type libraryList struct {
	key    libraryResultKey
	list   ui.ListState
	scroll ui.ScrollState
	items  []entry
	cached bool
}

func (b *browser) invalidateLibraryLists() {
	b.pinnedLibrary.cached = false
	b.watchedLibrary.cached = false
}

func (b *browser) drawLibraryList(c *ui.Context, kind string) {
	history, expanded := b.history, b.libraryExpanded
	items, view := b.data.Pins, &b.pinnedLibrary
	if history {
		items, view = b.data.History, &b.watchedLibrary
	}
	key := libraryResultKey{history, normalizeLibraryQuery(b.libraryQuery), kind}
	if view.key != key {
		*view = libraryList{key: key}
	}
	if !view.cached {
		// Keep a snapshot while row callbacks run. A callback can edit the
		// library in the same frame through the synchronous save path.
		updated := filterLibrary(items, key.query, kind)
		if len(updated) == 0 ||
			(view.scroll.Y == 0 && len(view.items) != 0 && updated[0].URL != view.items[0].URL) {
			view.list.ScrollTo(0, ui.Start)
		}
		view.items = updated
		view.cached = true
	}
	visible := view.items
	ui.Text(c, fmt.Sprintf("%d / %d 件", len(visible), len(items))).TextColor(c.Theme().TextMuted)
	if len(visible) == 0 {
		notice := "条件に一致する項目はありません。"
		if len(items) == 0 {
			notice = "視聴履歴はありません。"
			if !history {
				notice = "動画や検索結果を開き、上の「☆ 登録」でここに保存できます。"
			}
		}
		ui.Text(c, notice).TextColor(c.Theme().TextMuted).Wrap()
		return
	}
	view.list.Key = func(i int) any { return visible[i].URL }
	ui.List(c.Key(key), &view.list, len(visible), func(i int) {
		b.drawLibraryEntry(c, visible[i], history, expanded)
	}).TrackScroll(&view.scroll).Grow(1).MinHeight(0).Gap(4)
}

func (b *browser) drawLibraryEntry(c *ui.Context, item entry, history, expanded bool) {
	ui.Column(c).FillWidth().Gap(4).Children(func() {
		ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
			displayItem := b.savedSearchEntry(item)
			label := libraryEntryLabel(displayItem, history)
			button := ui.Button(c, "").Label(label).Tooltip(label).Grow(1).MinWidth(0).Justify(ui.Start).Children(func() {
				line := ui.Text(c, label).Wrap()
				if !expanded {
					line.MaxLines(2)
				}
			})
			if button.Clicked() {
				b.navigate(b.savedSearchURL(item))
				if !history && !b.official && b.index >= 0 && b.navigation[b.index].kind == screenSearch {
					b.nativeVisit().searchPin = item.URL
				}
			}
			if ui.Button(c, "×").Label(libraryDeleteLabel(displayItem, history)).Clicked() {
				b.remove(item)
			}
		})
		if expanded {
			ui.Text(c, item.openURL()).TextColor(c.Theme().TextMuted).Wrap()
		}
		if history {
			b.drawHistoryResume(c, item)
		}
	})
}
