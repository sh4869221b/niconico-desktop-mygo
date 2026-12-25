package main

import (
	"strconv"
	"testing"
	"time"
)

func TestPinIdentityBeforeCapacity(t *testing.T) {
	e, ok := makeEntry("https://www.nicovideo.jp/watch/sm123?from=90", "")
	if !ok {
		t.Fatal("invalid fixture")
	}
	var l library
	if result := l.addPin(e); result != pinAdded || !l.hasPin(e.URL) {
		t.Fatalf("add: %v, %+v", result, l.Pins)
	}
	l.Pins = append(l.Pins, make([]entry, libraryPinLimit-1)...)
	update := e
	update.Title, update.Target = "title", ""
	if result := l.addPin(update); result != pinRenamed || l.Pins[0].Target != e.Target || l.Pins[0].Title != update.Title {
		t.Fatalf("rename lost target: %v, %+v", result, l.Pins[0])
	}
	if result := l.addPin(e); result != pinDuplicate || l.Pins[0].Title != update.Title {
		t.Fatalf("duplicate: %v, %+v", result, l.Pins[0])
	}
	if result := l.addPin(entry{URL: "new"}); result != pinFull || len(l.Pins) != libraryPinLimit || l.hasPin("new") {
		t.Fatalf("full: %v, %d pins", result, len(l.Pins))
	}
}

func TestRecordVisitChecksCommittedIdentity(t *testing.T) {
	first := time.Unix(1000, 0).UTC()
	later := first.Add(time.Minute)
	e := entry{URL: "clip", Title: "updated", LastViewedAt: later}
	old := entry{URL: "clip", Title: "old", LastViewedAt: first, PositionKnown: true, PositionSeconds: 23, DurationSeconds: 60}
	other := old
	other.LastViewedAt = later.Add(time.Minute)
	for _, tc := range []struct {
		name        string
		hasPrevious bool
		previous    entry
		committed   time.Time
	}{
		{"deleted before title", false, entry{}, first},
		{"updated before title", true, other, first},
		{"updated before first save", true, other, time.Time{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var l library
			if tc.hasPrevious {
				l.History = []entry{tc.previous}
			}
			if recorded, changed := l.recordVisit(e, false, &tc.committed); changed || !recorded.IsZero() {
				t.Fatalf("stale visit accepted: %v, %t", recorded, changed)
			}
			if tc.hasPrevious != (len(l.History) == 1) || tc.hasPrevious && l.History[0] != tc.previous {
				t.Fatalf("stale event changed history: %+v", l.History)
			}
		})
	}
	l := library{History: []entry{old}}
	want := old
	want.Title = e.Title
	if recorded, changed := l.recordVisit(e, false, &first); !changed || recorded != first || l.History[0] != want {
		t.Fatalf("title update lost progress: %v, %t, %+v", recorded, changed, l.History)
	}
	if recorded, changed := l.recordVisit(e, false, &first); changed || recorded != first {
		t.Fatalf("replayed title: %v, %t", recorded, changed)
	}
	e.Title = e.URL
	want.LastViewedAt = later
	if recorded, changed := l.recordVisit(e, false, nil); !changed || recorded != later || l.History[0] != want {
		t.Fatalf("new visit lost prior title/progress: %v, %t, %+v", recorded, changed, l.History)
	}
}

func TestHistoryNewestFirstWithinLimit(t *testing.T) {
	var l library
	for i := 0; i <= libraryHistoryLimit; i++ {
		e := entry{URL: strconv.Itoa(i), LastViewedAt: time.Unix(int64(i), 0).UTC()}
		l.recordVisit(e, false, nil)
	}
	if len(l.History) != libraryHistoryLimit || l.History[0].URL != strconv.Itoa(libraryHistoryLimit) || l.History[libraryHistoryLimit-1].URL != "1" {
		t.Fatalf("unexpected retained visits: %+v", l.History)
	}
}
