package main

import (
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
	"path/filepath"
	"testing"
)

func TestSavedSearchSidebarShowsEffectiveOrder(t *testing.T) {
	pin, _ := makeEntry(home+"tag/kitty?sort=v", "kitty（再生数・降順 / 1ページ）")
	b := &browser{index: -1, closed: true, showLibrary: true, closeHelpAcknowledged: true, libraryPath: filepath.Join(t.TempDir(), "library.json"), searchSortPath: filepath.Join(t.TempDir(), "sort.json"), data: library{Pins: []entry{pin}}}
	if err := saveLibrary(b.libraryPath, b.data); err != nil {
		t.Fatal(err)
	}
	v := ui.NewTester(b.draw, 1260, 850)
	old := libraryEntryLabel(pin, false)
	if err := v.Click(old); err != nil {
		t.Fatal(err)
	}
	chooseSavedSearchOption(t, v, "並べ替え", 4)
	chooseSavedSearchOption(t, v, "並び順", 1)
	want := "[タグ検索の登録] kitty（コメント日時・昇順 / 1ページ）"
	if _, ok := v.Access(want); !ok {
		t.Fatalf("stale saved sidebar: %v", v.Texts())
	}
	if _, ok := v.Access("kitty（コメント日時・昇順 / 1ページ）を登録から削除"); !ok {
		t.Fatal("delete accessibility name uses old order")
	}
	if _, ok := v.Access("kitty（再生数・降順 / 1ページ）を登録から削除"); ok {
		t.Fatal("stale delete accessibility name remains")
	}
	if _, ok := v.Access(old); ok {
		t.Fatal("old order label remains")
	}
	if err := v.Click(want); err != nil {
		t.Fatal(err)
	}
	q := accountSearchParameters(b.navigation[b.index])
	if q.Get("sortKey") != "lastCommentTime" || q.Get("sortOrder") != "asc" {
		t.Fatal(q)
	}
	pref := searchSortPreference{Sort: "n", Ascending: true}
	pin.SearchOrder = &pref
	pin.Title = "custom name"
	if got := libraryEntryLabel(pin, false); got != "[タグ検索の登録] custom name" {
		t.Fatal(got)
	}
	if got := libraryDeleteLabel(pin, false); got != "custom nameを登録から削除" {
		t.Fatal(got)
	}
	if pin.Title != "custom name" {
		t.Fatal("custom name mutated")
	}
}
