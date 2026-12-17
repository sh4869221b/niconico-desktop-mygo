package main

import (
	"fmt"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"slices"
)

type libraryList struct {
	key    libraryResultKey
	scroll *ui.ScrollState
	list   *ui.ListElement[entry, string]
}

func (b *browser) invalidateLibraryLists() {
	if b.libraryListRevision != nil {
		b.libraryListRevision.Set(b.libraryListRevision.Peek() + 1)
	}
}

func (b *browser) drawLibraryList(kind string) {
	history, expanded := b.history, b.libraryExpanded
	view := &b.pinnedLibrary
	if history {
		view = &b.watchedLibrary
	}
	key := libraryResultKey{history, normalizeLibraryQuery(b.libraryQuery), kind}
	if view.scroll == nil || view.key != key {
		*view = libraryList{key: key, scroll: ui.NewScrollState()}
	}
	if b.libraryListRevision == nil {
		b.libraryListRevision = ui.NewSignal(uint64(0))
	}
	items := func() []entry {
		b.libraryListRevision.Get()
		if history {
			return b.data.History
		}
		return b.data.Pins
	}
	visible := ui.NewMemoFunc(func() []entry { return filterLibrary(items(), key.query, kind) }, slices.Equal)
	ui.Watch(func() string {
		rows := visible.Get()
		if len(rows) == 0 {
			return ""
		}
		return rows[0].URL
	}, func(next, previous string) {
		if next == "" || (previous != "" && next != previous && view.scroll.Y() == 0) {
			view.scroll.ScrollTo(0, 0)
		}
	})
	ui.Text(func() string { return fmt.Sprintf("%d / %d 件", len(visible.Get()), len(items())) }).Style(s.TextColor(s.Palette.TextMuted))
	ui.Show(func() bool { return len(visible.Get()) == 0 }, func() {
		ui.Text(func() string {
			if len(items()) != 0 {
				return "条件に一致する項目はありません。"
			}
			if history {
				return "視聴履歴はありません。"
			}
			return "動画や検索結果を開き、上の「☆ 登録」でここに保存できます。"
		}).Style(s.TextColor(s.Palette.TextMuted))
	})
	view.list = ui.List(visible, func(item entry) string { return item.URL }, func(item entry, _ ui.ListRow) {
		b.drawLibraryEntry(item, history, expanded)
	}).Style(s.Grow(1), s.MinHeight(0), s.Gap(4))
	view.list.TrackScroll(view.scroll)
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
					line.Style(s.MaxLines(2))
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
