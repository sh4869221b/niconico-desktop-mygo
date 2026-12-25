package main

import (
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/sh4869221b/niconico-desktop-mygo/internal/nicourl"
)

const (
	libraryPinLimit     = 500
	libraryHistoryLimit = 100
)

type entry struct {
	URL             string
	Title           string
	Kind            string
	Target          string                `json:",omitempty"`
	SearchOrder     *searchSortPreference `json:",omitempty"`
	LastViewedAt    time.Time             `json:",omitzero"`
	PositionKnown   bool                  `json:",omitempty"`
	PositionSeconds float64               `json:",omitempty"`
	DurationSeconds float64               `json:",omitempty"`
	Completed       bool                  `json:",omitempty"`
}
type library struct {
	Pins    []entry
	History []entry
}

type entryURL struct {
	canonical, kind string
	route           screenRoute
}

func classifyEntryURL(raw string) entryURL {
	if r, ok := desktopWatchRoute(raw); ok {
		return entryURL{canonical: raw, kind: "動画", route: r}
	}
	parsed := nicourl.ParseNavigation(raw)
	link, kind := canonicalNavigation(parsed)
	return entryURL{canonical: link, kind: kind, route: routeForNavigation(raw, parsed, link, kind)}
}

func makeEntry(raw, title string) (entry, bool) {
	x := classifyEntryURL(raw)
	if x.canonical == "" {
		return entry{}, false
	}
	e, _ := x.makeEntry(title)
	return e, true
}

func (x entryURL) identity() string {
	if x.route.officialBrowse {
		// Preserve the conditions that require an official browse page.
		return x.route.target
	}
	return x.canonical
}

func (x entryURL) makeEntry(title string) (entry, screenRoute) {
	r, u := x.route, x.identity()
	title = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, title))
	if title == "" {
		title = u
	}
	e := entry{URL: u, Title: truncateEntryTitle(title), Kind: x.kind}
	if r.kind == screenVideo {
		if start, ok := r.explicitStartTime(); ok {
			e.Target = u + "?from=" + strconv.FormatInt(int64(start/time.Second), 10)
		}
		return e, r
	}
	target, _ := url.Parse(u)
	if r.kind == screenSearch {
		// An explicit empty sort keeps the saved default ranking independent of later preferences.
		q := target.Query()
		if !q.Has("sort") {
			q.Set("sort", "")
		}
		target.RawQuery = q.Encode()
	}
	if r.kind != screenOfficial && r.page > 0 {
		q := target.Query()
		q.Set("page", strconv.Itoa(r.page+1))
		target.RawQuery = q.Encode()
	}
	if link := target.String(); link != u {
		e.Target = link
	}
	return e, r
}
func putFirst(xs []entry, x entry, limit int) []entry {
	xs = slices.DeleteFunc(xs, func(e entry) bool { return e.URL == x.URL })
	return slices.Insert(xs, 0, x)[:min(len(xs)+1, limit)]
}
func normalize(xs []entry, limit int, videosOnly bool) []entry {
	seen := make(map[string]bool, min(len(xs), limit))
	out := make([]entry, 0, min(len(xs), limit))
	for _, original := range xs {
		var x entryURL
		if original.Target != "" {
			x = classifyEntryURL(original.Target)
		}
		// A persisted target must still identify the stored resource.
		if x.canonical == "" || x.canonical != original.URL {
			x = classifyEntryURL(original.URL)
		}
		if x.canonical == "" || videosOnly && x.kind != "動画" {
			continue
		}
		if seen[x.identity()] {
			continue
		}
		e, r := x.makeEntry(original.Title)
		if r.kind == screenSearch {
			e.SearchOrder = validSearchPreference(original.SearchOrder)
		}
		if videosOnly {
			e.LastViewedAt = original.LastViewedAt.UTC()
			e = copyHistoryProgress(e, original)
		}
		seen[e.URL] = true
		out = append(out, e)
		if len(out) == limit {
			break
		}
	}
	return out
}

func (e entry) openURL() string {
	base := e.baseOpenURL()
	pref := validSearchPreference(e.SearchOrder)
	if pref == nil {
		return base
	}
	if r := routeFor(base); r.kind == screenSearch && !r.officialBrowse {
		sort, _ := findSearchSort(pref.Sort)
		target, _ := url.Parse(r.withSearchSort(sort, pref.Ascending).withPage(r.page).target)
		q := target.Query()
		// An explicit empty key keeps saved popular ranking independent of defaults.
		q.Set("sort", sort.urlKey)
		target.RawQuery = q.Encode()
		return target.String()
	}
	return base
}

func (e entry) baseOpenURL() string {
	if e.Target != "" {
		// Persisted targets must still identify the same resource.
		identity, _ := canonical(e.Target)
		if identity == e.URL {
			return e.Target
		}
	}
	return e.URL
}

func (e entry) hasPlaceholderTitle() bool {
	return e.URL != "" && e.Title == truncateEntryTitle(e.URL)
}

func truncateEntryTitle(title string) string {
	const limit = 160
	if len(title) <= limit {
		return title
	}
	count := 0
	for i := range title {
		if count == limit {
			return title[:i]
		}
		count++
	}
	return title
}

func (l library) pinTitleUpdate(e entry) int {
	if e.hasPlaceholderTitle() {
		return -1
	}
	return slices.IndexFunc(l.Pins, func(pin entry) bool {
		if pin.URL != e.URL || pin.Title == e.Title || !pin.hasPlaceholderTitle() {
			return false
		}
		switch e.Kind {
		case "キーワード検索", "タグ検索":
			return routeFor(pin.openURL()).page == routeFor(e.openURL()).page
		default:
			return true
		}
	})
}

func (l *library) fillPinTitle(e entry) bool {
	i := l.pinTitleUpdate(e)
	if i < 0 {
		return false
	}
	l.Pins[i].Title = e.Title
	return true
}

type pinResult uint8

const (
	pinFull pinResult = iota
	pinAdded
	pinRenamed
	pinDuplicate
)

func (l library) hasPin(url string) bool {
	return slices.ContainsFunc(l.Pins, func(item entry) bool { return item.URL == url })
}

func (l *library) addPin(e entry) pinResult {
	if l.hasPin(e.URL) {
		if l.fillPinTitle(e) {
			return pinRenamed
		}
		return pinDuplicate
	}
	if len(l.Pins) >= libraryPinLimit {
		return pinFull
	}
	l.Pins = putFirst(l.Pins, e, libraryPinLimit)
	return pinAdded
}

// recordVisit applies a visit to the latest library. A queued edit supplies
// the time of its committed visit, zero until the first successful save.
// Follow-up events may update that visit but cannot recreate a deleted one
// or overwrite a newer visit from another process.
func (l *library) recordVisit(next entry, continuing bool, committed *time.Time) (time.Time, bool) {
	i := slices.IndexFunc(l.History, func(e entry) bool { return e.URL == next.URL })
	if committed != nil {
		continuing = !committed.IsZero()
		if continuing && (i < 0 || !l.History[i].LastViewedAt.Equal(*committed)) {
			return time.Time{}, false
		}
		if !continuing && i >= 0 && l.History[i].LastViewedAt.After(next.LastViewedAt) {
			return time.Time{}, false
		}
	}
	if i >= 0 {
		previous := l.History[i]
		next = copyHistoryProgress(next, previous)
		if next.Title == next.URL {
			next.Title = previous.Title
		}
		if !previous.LastViewedAt.IsZero() && (continuing || previous.LastViewedAt.After(next.LastViewedAt)) {
			next.LastViewedAt = previous.LastViewedAt
		}
	}
	if len(l.History) > 0 && l.History[0] == next {
		return next.LastViewedAt, false
	}
	l.History = putFirst(l.History, next, libraryHistoryLimit)
	return next.LastViewedAt, true
}
