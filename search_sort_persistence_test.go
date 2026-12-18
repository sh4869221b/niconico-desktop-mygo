package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

func chooseSearchOption(t *testing.T, view *ui.Tester, label string, index int) {
	t.Helper()
	for i := 0; i < 40 && !view.Focused(label); i++ {
		view.Key(0, ui.KeyTab)
	}
	if !view.Focused(label) {
		t.Fatalf("cannot focus %s", label)
	}
	view.Key(0, ui.KeySpace)
	view.Key(0, ui.KeyHome)
	for range index {
		view.Key(0, ui.KeyDown)
	}
	view.Key(0, ui.KeyEnter)
}

func TestSearchSortPersistsBeforeAnotherSearch(t *testing.T) {
	for _, mode := range []string{"search/", "tag/"} {
		t.Run(mode, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "search-sort.json")
			b := &browser{index: -1, closed: true, searchSortPath: path}
			b.navigate(home + mode + "first")
			view := ui.NewTester(b.draw, 960, 650)
			chooseSearchOption(t, view, "並べ替え", 3)
			chooseSearchOption(t, view, "並び順", 1)
			want := searchSortPreference{Sort: "v", Ascending: true}
			// No search submission or shutdown callback is needed to save the choice.
			if got := loadSearchSort(path); got != want {
				t.Fatalf("immediate save=%+v", got)
			}
			b.navigate(home + "watch/sm9")
			b.moveNative(-1)
			b.searchInput.field = "fresh"
			if err := view.Click("タグ検索"); err != nil {
				t.Fatal(err)
			}
			if q := accountSearchParameters(b.navigation[b.index]); q.Get("sortKey") != "viewCount" || q.Get("sortOrder") != "asc" {
				t.Fatal(q)
			}
			restarted := &browser{index: -1, closed: true, searchDefault: loadSearchSort(path)}
			restarted.searchInput.field = "new keyword"
			restartedView := ui.NewTester(restarted.draw, 960, 650)
			if err := restartedView.Click("検索"); err != nil {
				t.Fatal(err)
			}
			if q := accountSearchParameters(restarted.navigation[restarted.index]); q.Get("sortKey") != "viewCount" || q.Get("sortOrder") != "asc" {
				t.Fatal(q)
			}
			// Visiting an explicit old order must not replace the user's default.
			b.navigate(home + "search/old?sort=f&order=d")
			b.presentNativeResult(catalogPage{title: "old result"}, nil)
			if b.searchDefault != want || loadSearchSort(path) != want {
				t.Fatal("result/navigation overwrote default")
			}
		})
	}
}

func TestSearchSortRetriesFailedSaveOfSamePreference(t *testing.T) {
	dir := t.TempDir()
	blocked := filepath.Join(dir, "blocked")
	if err := os.WriteFile(blocked, []byte("file prevents directory creation"), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(blocked, "search-sort.json")
	b := &browser{searchSortPath: path}
	sort, _ := findSearchSort("v")
	b.rememberSearchSort(sort, true)
	if b.searchSortNotice == "" {
		t.Fatal("missing failure notice")
	}
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	b.index = -1
	b.closed = true
	b.navigate(home + "search/retry")
	view := ui.NewTester(b.draw, 960, 650)
	if err := view.Click("並べ替えの保存を再試行"); err != nil {
		t.Fatal(err)
	}
	if b.searchSortNotice != "" || loadSearchSort(path) != (searchSortPreference{Sort: "v", Ascending: true}) {
		t.Fatalf("same preference was never retried: %q", b.searchSortNotice)
	}
}
