package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func librarySidebarFixture(n int) []entry {
	items := make([]entry, n)
	for i := range items {
		items[i] = entry{Kind: "動画", URL: fmt.Sprintf("%swatch/sm%d", home, i+1), Title: fmt.Sprintf("計測動画 %03d", i)}
	}
	return items
}

func TestLibrarySidebarBuildsVisibleRowsAndTabsThroughThem(t *testing.T) {
	items := librarySidebarFixture(500)
	b := &browser{index: -1, closed: true, showLibrary: true, closeHelpAcknowledged: true, data: library{Pins: items}}
	view := ui.NewTester(b.draw, 1260, 850)
	if !view.HasText("500 / 500 件") {
		t.Fatal("total should include offscreen items")
	}
	built := 0
	for _, title := range view.Texts() {
		if strings.HasPrefix(title, "[動画の登録] 計測動画 ") {
			built++
		}
	}
	if built == 0 || built > 80 {
		t.Fatalf("built %d labelled nodes for 500 items", built)
	}
	first, later := libraryEntryLabel(items[0], false), libraryEntryLabel(items[50], false)
	if _, ok := view.AccessNamed(libraryEntryLabel(items[499], false)); ok {
		t.Fatal("distant item was built before scrolling")
	}
	clickLibraryControl(t, view, first)
	view.Key(0, ui.KeyTab)
	if !view.Focused(libraryDeleteLabel(items[0], false)) {
		t.Fatal("fixture did not place focus on the first delete button")
	}
	for i := 1; i <= 50; i++ {
		view.Key(0, ui.KeyTab)
		if !view.Focused(libraryEntryLabel(items[i], false)) {
			t.Fatalf("Tab skipped the open button at row %d", i)
		}
		view.Key(0, ui.KeyTab)
		if !view.Focused(libraryDeleteLabel(items[i], false)) {
			t.Fatalf("Tab skipped the delete button at row %d", i)
		}
	}
	if row, ok := view.AccessNamed(later); !ok || row.Offscreen {
		t.Fatal("keyboard traversal did not scroll the focused row into view")
	}
	if row, ok := view.AccessNamed(first); ok && !row.Offscreen {
		t.Fatal("the library did not move past its first row")
	}
}

func TestLibrarySidebarKeepsAnchorAndRefreshesAfterSaveRetry(t *testing.T) {
	items := librarySidebarFixture(100)
	b, receive := newLibrarySaveTestBrowser(t, library{Pins: items})
	b.libraryQuery = "計測動画"
	view := ui.NewTester(b.draw, 1260, 850)
	first, ok := view.AccessNamed(libraryEntryLabel(items[0], false))
	if !ok || first.Offscreen {
		t.Fatal("first row missing")
	}
	for range 3 {
		view.Scroll(ui.Point{X: first.Bounds.X + 20, Y: first.Bounds.Y + 10}, 0, 370)
	}
	i, last := b.pinnedLibrary.list.Visible()
	if i < 2 || last < i+2 {
		t.Fatalf("test did not scroll to multiple rows: %d..%d", i, last)
	}
	anchorName := libraryEntryLabel(items[i], false)
	target := items[i+2]
	before, _ := view.AccessNamed(anchorName)
	clickLibraryControl(t, view, "視聴履歴")
	clickLibraryControl(t, view, "登録済み")
	clickLibraryControl(t, view, "登録・履歴")
	clickLibraryControl(t, view, "登録・履歴")
	if now, ok := view.AccessNamed(anchorName); !ok || now.Bounds.Y != before.Bounds.Y {
		t.Fatalf("scroll position changed after switching tabs and hiding: %v to %v", before.Bounds, now.Bounds)
	}

	// Pretend another app instance inserted a row, then the first save
	// failed. A retry must reread the file and update the filtered snapshot.
	if err := os.WriteFile(b.libraryPath, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	deleteLabel := libraryDeleteLabel(target, false)
	clickLibraryControl(t, view, deleteLabel)
	receive()
	view.Frame()
	if !view.HasText("100 / 100 件") || !b.librarySaves.failed {
		t.Fatal("failed deletion changed the visible library")
	}
	newItem := entry{Kind: "動画", URL: home + "watch/sm501", Title: "計測動画 追加"}
	if err := saveLibrary(b.libraryPath, library{Pins: append([]entry{newItem}, items...)}); err != nil {
		t.Fatal(err)
	}
	clickLibraryControl(t, view, "保存を再試行")
	receive()
	view.Frame()
	if now, ok := view.AccessNamed(anchorName); !ok || now.Bounds.Y != before.Bounds.Y || b.librarySaves.failed {
		t.Fatalf("retry lost the visible anchor: %v to %v", before.Bounds, now.Bounds)
	}
	if _, ok := view.AccessNamed(deleteLabel); ok {
		t.Fatal("deleted row was built from the stale filtered snapshot")
	}
	clickLibraryControl(t, view, "元に戻す")
	receive()
	view.Frame()
	if _, ok := view.AccessNamed(deleteLabel); !ok || !view.HasText("101 / 101 件") {
		t.Fatal("undo did not restore the filtered row or count")
	}
}

func TestLibrarySidebarShowsNewHistoryAtTopAndPreservesResumeControls(t *testing.T) {
	items := librarySidebarFixture(50)
	items[0].LastViewedAt = time.Date(2026, 11, 28, 21, 34, 0, 0, time.Local)
	items[0].PositionKnown, items[0].PositionSeconds, items[0].DurationSeconds = true, 63, 180
	b, receive := newLibrarySaveTestBrowser(t, library{History: items})
	view := ui.NewTester(b.draw, 850, 740)
	clickLibraryControl(t, view, "視聴履歴")
	before, ok := view.AccessNamed(libraryEntryLabel(items[0], true))
	if !ok || before.Offscreen {
		t.Fatal("first history row is not visible")
	}
	resume := items[0].Title + "を続きから再生"
	if row, ok := view.AccessNamed(resume); !ok || row.Offscreen || !row.Focusable ||
		!view.HasText("最終視聴: 2026-11-28 21:34") || !view.HasText("視聴位置: 1:03 / 3:00") {
		t.Fatal("history row lost its position or resume control")
	}
	newItem := entry{Kind: "動画", URL: home + "watch/sm501", Title: "追加した履歴"}
	b.mutateLibrary(func(data *library) bool {
		data.History = append([]entry{newItem}, data.History...)
		return true
	}, nil)
	receive()
	view.Frame()
	if row, ok := view.AccessNamed(libraryEntryLabel(newItem, true)); !ok || row.Offscreen || row.Bounds.Y != before.Bounds.Y {
		t.Fatalf("new history row did not appear first: %v, want Y=%v", row.Bounds, before.Bounds.Y)
	}
	clickLibraryControl(t, view, "ライブラリを広く表示")
	if !view.HasText(newItem.URL) || !view.HasText("51 / 51 件") {
		t.Fatal("wide history did not show its URL and count")
	}
}

func BenchmarkLibrarySidebar(b *testing.B) {
	for _, scenario := range []struct {
		name    string
		entries int
		query   string
	}{
		{name: "empty"},
		{name: "10", entries: 10},
		{name: "100", entries: 100},
		{name: "500", entries: 500},
		{name: "500_filtered", entries: 500, query: "計測動画 0"},
	} {
		b.Run(scenario.name, func(b *testing.B) {
			app := &browser{index: -1, closed: true, showLibrary: true, closeHelpAcknowledged: true,
				data: library{Pins: librarySidebarFixture(scenario.entries)}, libraryQuery: scenario.query}
			rec := ui.NewRecorder(app.draw, ui.RecorderOptions{Width: 1260, Height: 850})
			defer rec.Close()
			rec.Frame(0, nil)
			b.ReportAllocs()
			b.ResetTimer()
			for i := range b.N {
				rec.Frame(time.Second/60*time.Duration(i+1), nil)
			}
		})
	}
}
