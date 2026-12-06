package main

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestNarrowSearchKeepsResultsReachableDuringTagLookup(t *testing.T) {
	tagBackSynctest(t, func(t *testing.T) {
		const firstTitle = "作品 01"
		const selectedTitle = "作品 20"
		longTag := strings.Repeat("長いタグ", 12)
		release := make(chan struct{})
		b, view, pump := newTagBackFixture(t, func(req *http.Request) (*http.Response, error) {
			select {
			case <-release:
			case <-req.Context().Done():
				return nil, req.Context().Err()
			}
			return testResponse(200, fmt.Sprintf(`{"meta":{"status":200},"data":[{"contentId":"sm20","tags":"%s タグ二つ目"}]}`, longTag)), nil
		})
		defer func() { b.cancelLoad(); pump() }()
		b.showLibrary = true
		b.searchInput.field = strings.Repeat("長い動画のタイトル", 12)
		view.SetSize(640, 520)
		view.SetScale(1.5)
		view.SetDark(true)
		clickTagBackFixture(t, view, "検索", pump)
		title, ok := view.AccessByRole(ui.RoleButton, firstTitle)
		if !ok || title.Offscreen || title.Bounds.H <= 0 {
			t.Fatal("first search result is outside the viewport")
		}
		if err := view.Click("結果へ移動"); err != nil || !view.Focused(b.searchInput.term) {
			t.Fatal("could not focus the full search heading")
		}
		heading, ok := view.Access(b.searchInput.term)
		if !ok || heading.Description != b.searchInput.term {
			t.Fatal("the abbreviated heading lost its full query")
		}
		page, ok := view.Access("移動先ページ")
		if !ok || page.Offscreen || page.Bounds.H <= 0 {
			t.Fatal("the long query pushed the page controls out of view")
		}
		// The page controls remain in the keyboard path through the header.
		for range 20 {
			if view.Focused("移動先ページ") {
				break
			}
			view.Key(0, ui.KeyTab)
		}
		page, ok = view.Access("移動先ページ")
		if !ok || !page.Focused || page.Offscreen || page.Bounds.H <= 0 {
			t.Fatalf("page control unreachable: %+v", page)
		}
		visit := b.nativeVisit()
		visit.list.ScrollTo(19, ui.Start)
		view.Frame()
		clickTagBackFixture(t, view, selectedTitle, pump)
		clickTagBackFixture(t, view, "戻る", pump)
		before, _ := visit.list.Visible()
		if !view.Focused(selectedTitle) || before < 10 {
			t.Fatal("Back did not restore the selected video")
		}
		close(release)
		pump()
		after, _ := visit.list.Visible()
		button, ok := view.Access("タグ検索 " + longTag)
		selected, shown := view.AccessByRole(ui.RoleButton, selectedTitle)
		if !ok || button.Description != longTag || !shown || selected.Offscreen ||
			!view.Focused(selectedTitle) || before != after {
			t.Fatalf("tag update displaced the result: first row %d -> %d, selected %+v, tag %+v", before, after, selected, button)
		}
	})
}
