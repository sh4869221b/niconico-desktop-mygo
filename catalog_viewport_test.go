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
		var metadata []string
		for i := 1; i <= 32; i++ {
			metadata = append(metadata, fmt.Sprintf(`{"contentId":"sm%d","tags":"%s タグ二つ目"}`, i, longTag))
		}
		b, view, pump := newTagBackFixture(t, func(req *http.Request) (*http.Response, error) {
			select {
			case <-release:
			case <-req.Context().Done():
				return nil, req.Context().Err()
			}
			return testResponse(200, `{"meta":{"status":200},"data":[`+strings.Join(metadata, ",")+`]}`), nil
		})
		defer func() { b.cancelLoad(); pump() }()
		b.showLibrary = true
		b.searchInput.field = strings.Repeat("長い動画のタイトル", 12)
		view.Resize(640, 520)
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
		heading, ok := view.AccessNamed(b.searchInput.term)
		if !ok || heading.Description != b.searchInput.term {
			t.Fatal("the abbreviated heading lost its full query")
		}
		page, ok := view.AccessNamed("移動先ページ")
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
		page, ok = view.AccessNamed("移動先ページ")
		if !ok || !page.Focused || page.Offscreen || page.Bounds.H <= 0 {
			t.Fatalf("page control unreachable: %+v", page)
		}
		visit := b.nativeVisit()
		// Scroll until the target title enters from below, leaving part of the
		// preceding result in view. It will grow when its own tags arrive.
		for range 200 {
			selected, ok := view.AccessByRole(ui.RoleButton, selectedTitle)
			if ok && selected.Bounds.H >= 20 {
				break
			}
			view.Scroll(ui.Point{X: title.Bounds.X + 20, Y: title.Bounds.Y + 10}, 0, 12)
		}
		clickTagBackFixture(t, view, selectedTitle, pump)
		clickTagBackFixture(t, view, "戻る", pump)
		before, _ := visit.list.Visible()
		if !view.Focused(selectedTitle) || before < 10 {
			t.Fatal("Back did not restore the selected video")
		}
		close(release)
		pump()
		after, _ := visit.list.Visible()
		button, ok := view.AccessNamed("タグ検索 " + longTag)
		selected, shown := view.AccessByRole(ui.RoleButton, selectedTitle)
		if !ok || button.Description != longTag || !shown || selected.Offscreen ||
			!view.Focused(selectedTitle) || selected.Bounds.H <= 0 || after < before || after > before+1 {
			t.Fatalf("updated result: first row %d -> %d, focused=%v bounds=%v, full tag=%v", before, after, selected.Focused, selected.Bounds, ok && button.Description == longTag)
		}
		clickTagBackFixture(t, view, selectedTitle, pump)
		if b.current() != home+"watch/sm20" {
			t.Fatal("visible title did not open its detail after the metadata update")
		}
	})
}
