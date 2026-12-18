package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/sh4869221b/niconico-mygo-shared/mygo"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

func TestSavedTagSearchRetainsChangedSortOnReselect(t *testing.T) {
	for _, mode := range []string{"tag/", "search/"} {
		t.Run(mode, func(t *testing.T) {

			pin, _ := makeEntry(home+mode+"kitty", "保存したタグ条件")
			other, _ := makeEntry(home+"tag/other?sort=v&order=a", "別条件")
			sameTerm, _ := makeEntry(home+mode+"kitty?sort=f", "同じ語の別条件")
			path := filepath.Join(t.TempDir(), "library.json")
			b := &browser{index: -1, closed: true, showLibrary: true, closeHelpAcknowledged: true, libraryPath: path, searchSortPath: filepath.Join(t.TempDir(), "search-sort.json"), data: library{Pins: []entry{pin, other, sameTerm}}}
			if err := saveLibrary(path, b.data); err != nil {
				t.Fatal(err)
			}
			view := ui.NewTester(b.draw, 1260, 850)
			label := libraryEntryLabel(pin, false)
			if err := view.Click(label); err != nil {
				t.Fatal(err)
			}
			chooseSavedSearchOption(t, view, "並べ替え", 4) // コメント日時
			if got := accountSearchParameters(b.navigation[b.index]).Get("sortKey"); got != "lastCommentTime" {
				t.Fatal(got)
			}
			if err := view.Click(label); err != nil {
				t.Fatal(err)
			}
			if got := accountSearchParameters(b.navigation[b.index]).Get("sortKey"); got != "lastCommentTime" {
				t.Fatalf("reselected saved tag reverted to %s", got)
			}
			saved, err := loadLibrary(path)
			if err != nil {
				t.Fatal(err)
			}
			if saved.Pins[1] != other || saved.Pins[2] != sameTerm {
				t.Fatal("another explicit saved condition changed")
			}
			if got := accountSearchParameters(routeFor(saved.Pins[0].openURL())).Get("sortKey"); got != "lastCommentTime" {
				t.Fatalf("restart lost pin order: %s", got)
			}
			// An unrelated new search must not update this saved condition.
			b.navigate(home + mode + "kitty?sort=v")
			view.Frame()
			chooseSavedSearchOption(t, view, "並べ替え", 2)
			saved, _ = loadLibrary(path)
			if got := accountSearchParameters(routeFor(saved.Pins[0].openURL())).Get("sortKey"); got != "lastCommentTime" {
				t.Fatal("unrelated search overwrote saved condition")
			}
		})
	}
}

func TestSavedSearchPendingOrderSurvivesOldAcknowledgementAndRetry(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprint(fail), func(t *testing.T) {
			pin, _ := makeEntry(home+"tag/kitty?page=3", "保存した条件")
			b, receive := newLibrarySaveTestBrowser(t, library{Pins: []entry{pin}})
			b.win = new(mygo.Window)
			b.catalog = newCatalog(nil)
			b.catalog.http.Transport = requestFunc(func(*http.Request) (*http.Response, error) { return testResponse(503, ""), nil })
			b.dispatchCatalog = func(func()) {} // Results cannot change the preference being tested.
			b.searchSortPath = filepath.Join(t.TempDir(), "search-sort.json")
			view := ui.NewTester(b.draw, 1260, 850)
			label := libraryEntryLabel(pin, false)
			if err := view.Click(label); err != nil {
				t.Fatal(err)
			}
			if fail {
				if err := os.Remove(b.libraryPath); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(b.libraryPath, 0700); err != nil {
					t.Fatal(err)
				}
			}
			chooseSavedSearchOption(t, view, "並べ替え", 4)
			// Reselect before the disk transaction is acknowledged.
			if err := view.Click(label); err != nil {
				t.Fatal(err)
			}
			if q := accountSearchParameters(b.navigation[b.index]); q.Get("sortKey") != "lastCommentTime" || q.Get("page") != "3" {
				t.Fatal(q)
			}
			if fail {
				receive()
				if !b.librarySaves.failed {
					t.Fatal("missing save failure")
				}
				if err := os.Remove(b.libraryPath); err != nil {
					t.Fatal(err)
				}
				if err := saveLibrary(b.libraryPath, library{Pins: []entry{pin}}); err != nil {
					t.Fatal(err)
				}
				view.Frame()
				if err := view.Click("保存を再試行"); err != nil {
					t.Fatal(err)
				}
				receive()
			} else {
				// A later choice remains visible even if the earlier acknowledgement arrives.
				chooseSavedSearchOption(t, view, "並び順", 1)
				receive()
				if q := accountSearchParameters(routeFor(b.savedSearchURL(b.data.Pins[0]))); q.Get("sortOrder") != "asc" {
					t.Fatal(q)
				}
				receive()
			}
			got, err := loadLibrary(b.libraryPath)
			if err != nil {
				t.Fatal(err)
			}
			if q := accountSearchParameters(routeFor(got.Pins[0].openURL())); q.Get("sortKey") != "lastCommentTime" || q.Get("page") != "3" {
				t.Fatal(q)
			}
		})
	}
}

func TestSavedSearchOverrideValidation(t *testing.T) {
	pin, _ := makeEntry(home+"tag/kitty?sort=f&order=a&page=3", "legacy")
	invalid := searchSortPreference{Sort: "unsupported", Ascending: true}
	pin.SearchOrder = &invalid
	if got := pin.openURL(); got != pin.baseOpenURL() {
		t.Fatal("invalid override accepted", got)
	}
	normalized := normalize([]entry{pin}, 500, false)
	if normalized[0].SearchOrder != nil {
		t.Fatal("invalid override retained")
	}
	sort, _ := findSearchSort("n")
	pref := searchSortPreference{Sort: sort.urlKey, Ascending: true}
	pin.SearchOrder = &pref
	normalized = normalize([]entry{pin}, 500, false)
	if normalized[0].URL != pin.URL || normalized[0].Target != pin.Target || normalized[0].Title != pin.Title {
		t.Fatal("saved identity/page/name changed")
	}
	if q := accountSearchParameters(routeFor(normalized[0].openURL())); q.Get("sortKey") != "lastCommentTime" || q.Get("sortOrder") != "asc" || q.Get("page") != "3" {
		t.Fatal(q)
	}
}

func chooseSavedSearchOption(t *testing.T, view *ui.Tester, label string, index int) {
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
