package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
// TODO(mygo 1.0): a ui.ScrollState is made with ui.NewScrollState() and bound with .TrackScroll(state); read its X(), Y(), MaxX() and MaxY(), and scroll with state.ScrollTo(x, y) (math.MaxFloat32 is the end)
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

func (b *browser) drawLibraryList(kind string) {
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
			view.list.ScrollTo(0, s.Start)
		}
		view.items = updated
		view.cached = true
	}
	visible := view.items
	ui.Textf("%d / %d 件", len(visible), len(items)).Style(s.TextColor(s.Palette.TextMuted))
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(visible) == 0 {
		notice := "条件に一致する項目はありません。"
		if len(items) == 0 {
			notice = "視聴履歴はありません。"
			if !history {
				notice = "動画や検索結果を開き、上の「☆ 登録」でここに保存できます。"
			}
		}
		ui.Text(notice).Style(s.TextColor(s.Palette.TextMuted))
		return
	}
	view.list.Key = func(i int) any { return visible[i].URL }
	// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
	ui.List(&view.list, len(visible), func(i int) {
		b.drawLibraryEntry(visible[i], history, expanded)
	}).Key(key).
		TrackScroll(&view.scroll).Style(s.Grow(1), s.MinHeight(0), s.Gap(4))
}

func (b *browser) drawLibraryEntry(item entry, history, expanded bool) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
			displayItem := b.savedSearchEntry(item)
			label := libraryEntryLabel(displayItem, history)
			button := ui.Button("").Label(label).Tooltip(label).Style(s.Grow(1), s.MinWidth(0), s.Justify(s.Start)).Children(func() {
				line := ui.Text(label)
				if !expanded {
					// TODO(mygo 1.0): .MaxLines is an attribute now: put s.MaxLines(…) in the element's Style, given a signal or a function of the state
					line.MaxLines(2)
				}
			})
			button.OnClick(func() {
				b.navigate(b.savedSearchURL(item))
				if !history && !b.official && b.index >= 0 && b.navigation[b.index].kind == screenSearch {
					b.nativeVisit().searchPin = item.URL
				}
			})
			ui.Button("×").Label(libraryDeleteLabel(displayItem, history)).OnClick(func() {
				b.remove(item)
			})
		})
		if expanded {
			ui.Text(item.openURL()).Style(s.TextColor(s.Palette.TextMuted))
		}
		if history {
			b.drawHistoryResume(item)
		}
	})
}
