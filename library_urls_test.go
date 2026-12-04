package main

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadLibraryPreservesLegacyURLsAndDuplicateWinner(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.json")
	viewed := time.Date(2025, 1, 2, 3, 4, 5, 0, time.FixedZone("fixture", 9*3600))
	video := entry{URL: home + "watch/sm9", Target: "https://nico.ms/SM9?from=21", Title: "  first\x00 title  ", LastViewedAt: viewed,
		PositionKnown: true, PositionSeconds: 18, DurationSeconds: 120}
	other := entry{URL: "https://sp.nicovideo.jp/watch/SM9?from=7", Title: "later duplicate"}
	search := entry{URL: home + "tag/C%2B%2B", Target: home + "tag/C%2B%2B?page=2", Title: "C++", SearchOrder: &searchSortPreference{Sort: "v", Ascending: true}}
	official := entry{URL: home + "search/tag?unsupported=1", Title: "official", SearchOrder: search.SearchOrder}
	user := entry{URL: home + "user/123/video?page=3", Title: "publisher"}
	bad := entry{URL: home + "watch/sm10", Target: home + "watch/sm11?from=9", Title: "wrong target"}
	invalid := entry{URL: home + "watch/%xy", Title: "invalid"}
	if err := saveLibrary(path, library{Pins: []entry{video, other, search, official, user, bad, invalid}, History: []entry{search, video, other}}); err != nil {
		t.Fatal(err)
	}
	got, err := loadLibrary(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Pins) != 5 || len(got.History) != 1 {
		t.Fatalf("unexpected normalized rows: %+v", got)
	}
	pin, history := got.Pins[0], got.History[0]
	if pin.Title != "first title" || pin.Target != home+"watch/sm9?from=21" || pin.Kind != "動画" || !pin.LastViewedAt.IsZero() ||
		history.LastViewedAt != viewed.UTC() || !history.PositionKnown || history.PositionSeconds != 18 || history.DurationSeconds != 120 {
		t.Fatalf("video identity, title or progress changed: %+v / %+v", pin, history)
	}
	if tag := got.Pins[1]; tag.URL != search.URL || tag.Target != search.Target+"&sort=" || tag.SearchOrder == nil || *tag.SearchOrder != *search.SearchOrder {
		t.Fatalf("escaped search, page or sort changed: %+v", tag)
	}
	if e := got.Pins[2]; e.URL != official.URL || e.SearchOrder != nil {
		t.Fatalf("official-only conditions or sort changed: %+v", e)
	}
	if e := got.Pins[3]; e.URL != home+"user/123/video" || e.Target != user.URL || got.Pins[4].Target != "" {
		t.Fatalf("user page or unrelated target changed: %+v / %+v", e, got.Pins[4])
	}
}

func BenchmarkLoadLibraryURLs(b *testing.B) {
	for _, tc := range []struct {
		name          string
		pins, history int
		duplicates    bool
	}{
		{"empty", 0, 0, false}, {"small", 10, 2, false}, {"full", 500, 100, false}, {"legacyDuplicates", 500, 100, true},
	} {
		b.Run(tc.name, func(b *testing.B) {
			path := filepath.Join(b.TempDir(), "library.json")
			var l library
			for i := range tc.pins {
				e := entry{URL: fmt.Sprintf("%swatch/sm%d", home, i+1), Title: fmt.Sprintf("Fixture %d", i)}
				l.Pins = append(l.Pins, e)
				if i < tc.history {
					l.History = append(l.History, e)
				}
				if tc.duplicates {
					l.Pins = append(l.Pins, entry{URL: fmt.Sprintf("https://nico.ms/SM%d?from=4", i+1), Title: "duplicate"})
				}
			}
			if err := saveLibrary(path, l); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				out, err := loadLibrary(path)
				if err != nil || len(out.Pins) != tc.pins || len(out.History) != tc.history {
					b.Fatalf("load failed: %v", err)
				}
			}
		})
	}
}
