package main

import "strings"

var libraryKinds = []string{"すべての種類", "動画", "キーワード検索", "タグ検索", "マイリスト", "ユーザー", "シリーズ"}

type libraryResultKey struct {
	history     bool
	query, kind string
}

func normalizeLibraryQuery(query string) string {
	return strings.ToLower(strings.TrimSpace(query))
}

func filterLibrary(items []entry, query, kind string) []entry {
	query = normalizeLibraryQuery(query)
	out := make([]entry, 0, len(items))
	all := kind == "" || kind == "すべての種類"
	if query == "" && all {
		return append(out, items...)
	}
	multiline := strings.Contains(query, "\n")
	for i := range items {
		item := &items[i]
		if !all && item.Kind != kind {
			continue
		}
		// Only multi-line queries can span the title/URL separator.
		if multiline {
			if !strings.Contains(strings.ToLower(item.Title+"\n"+item.URL), query) {
				continue
			}
		} else if query != "" && !strings.Contains(strings.ToLower(item.Title), query) &&
			!strings.Contains(strings.ToLower(item.URL), query) {
			continue
		}
		out = append(out, *item)
	}
	return out
}
func libraryEntryLabel(item entry, history bool) string {
	unit := item.Kind + "の登録"
	name := item.Title
	if !history {
		name = effectiveSavedSearchTitle(item)
	}
	if history {
		unit = "動画の視聴履歴"
	} else if item.hasPlaceholderTitle() {
		name = "仮の名前: " + name
	}

	return "[" + unit + "] " + name
}

// Preserve custom names; only regenerate the title the app originally created.
func effectiveSavedSearchTitle(item entry) string {
	if validSearchPreference(item.SearchOrder) != nil {
		base, effective := routeFor(item.baseOpenURL()), routeFor(item.openURL())
		if base.kind == screenSearch && !base.officialBrowse && item.Title == searchOrderTitle(base.key, base) {
			return searchOrderTitle(base.key, effective)
		}
	}
	return item.Title
}
