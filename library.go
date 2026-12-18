package main

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/sh4869221b/niconico-desktop-mygo/internal/nicourl"
	"github.com/sh4869221b/niconico-mygo-shared/bounded"
)

const maxLibraryBytes = 2_000_000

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
func loadLibrary(path string) (library, error) {
	raw, err := readLibrary(path)
	if err != nil {
		return library{}, err
	}
	return decodeLibrary(raw)
}

// A nil result denotes a missing file, distinct from an empty, invalid file.
func readLibrary(path string) ([]byte, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var size int64
	if info, err := f.Stat(); err == nil {
		size = info.Size()
	}
	raw, err := bounded.Read(f, size, maxLibraryBytes)
	if err != nil {
		return nil, err
	}
	if len(raw) > maxLibraryBytes {
		return nil, errors.New("library exceeds size limit")
	}
	return raw, nil
}

func decodeLibrary(raw []byte) (library, error) {
	if raw == nil {
		return library{}, nil
	}
	var l *library
	if err := json.Unmarshal(raw, &l); err != nil {
		return library{}, err
	}
	if l == nil {
		return library{}, errors.New("library is not an object")
	}
	l.Pins = normalize(l.Pins, 500, false)
	l.History = normalize(l.History, 100, true)
	return *l, nil
}
func saveLibrary(path string, l library) error {
	data, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return err
	}
	if len(data) > maxLibraryBytes {
		return errors.New("library exceeds size limit")
	}
	dir := filepath.Dir(path)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".library-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = observeLibrary60("write", func() error { _, e := f.Write(data); return e }); err != nil {
		f.Close()
		return err
	}
	if err = observeLibrary60("sync", f.Sync); err != nil {
		f.Close()
		return err
	}
	if err = observeLibrary60("close", f.Close); err != nil {
		return err
	}
	return observeLibrary60("rename", func() error { return os.Rename(f.Name(), path) })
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
