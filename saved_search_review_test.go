package main

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

func TestSavedPopularOrderingRemainsExplicitAfterOtherSearchChanges(t *testing.T) {
	for _, mode := range []string{"tag/", "search/"} {
		t.Run(mode, func(t *testing.T) {
			pin, _ := makeEntry(home+mode+"kitty?sort=v", "saved")
			b := &browser{index: -1, closed: true, showLibrary: true, closeHelpAcknowledged: true, libraryPath: filepath.Join(t.TempDir(), "library.json"), searchSortPath: filepath.Join(t.TempDir(), "sort.json"), data: library{Pins: []entry{pin}}}
			if err := saveLibrary(b.libraryPath, b.data); err != nil {
				t.Fatal(err)
			}
			v := ui.NewTester(b.draw, 1260, 850)
			label := libraryEntryLabel(pin, false)
			if err := v.Click(label); err != nil {
				t.Fatal(err)
			}
			chooseSavedSearchOption(t, v, "並べ替え", 0)
			b.navigate(home + "search/unrelated?sort=f")
			v.Frame()
			chooseSavedSearchOption(t, v, "並べ替え", 3)
			if err := v.Click(label); err != nil {
				t.Fatal(err)
			}
			if q := accountSearchParameters(b.navigation[b.index]); q.Get("sortKey") != "hot" || q.Get("sortOrder") != "none" {
				t.Fatalf("saved popular order was overwritten: %v", q)
			}
			reloaded, err := loadLibrary(b.libraryPath)
			if err != nil {
				t.Fatal(err)
			}
			if q := accountSearchParameters(routeFor(reloaded.Pins[0].openURL())); q.Get("sortKey") != "hot" {
				t.Fatal(q)
			}
		})
	}
}

func TestPendingSavedSearchABAUsesLatestRequestThroughFailure(t *testing.T) {
	pin, _ := makeEntry(home+"tag/kitty", "saved")
	// Drive the real queue requests and completion receiver without timing races.
	// A and B are durable in order; the latest A then fails and is retried.
	session := &librarySaveSession{queue: &librarySaveQueue{requests: make(chan librarySaveRequest, 16), retry: make(chan struct{}, 1)}}
	b := &browser{librarySaves: session, data: library{Pins: []entry{pin}}}
	a, _ := findSearchSort("v")
	bb, _ := findSearchSort("n")
	b.rememberSavedSearchSort(pin.URL, a, false)
	b.rememberSavedSearchSort(pin.URL, bb, true)
	b.rememberSavedSearchSort(pin.URL, a, false)
	requests := []librarySaveRequest{<-session.queue.requests, <-session.queue.requests, <-session.queue.requests}
	durable := library{Pins: []entry{pin}}
	receive := func(index int, err error) {
		t.Helper()
		changed := false
		if err == nil {
			changed = requests[index].edit(&durable)
		}
		b.receiveLibrarySave(session, librarySaveResult{request: requests[index], library: durable, changed: changed, err: err})
	}
	checkA := func() {
		t.Helper()
		q := accountSearchParameters(routeFor(b.savedSearchURL(b.data.Pins[0])))
		if q.Get("sortKey") != "viewCount" || q.Get("sortOrder") != "desc" {
			t.Fatalf("old acknowledgement replaced latest A: %v", q)
		}
	}
	receive(0, nil)
	receive(1, nil)
	checkA()
	receive(2, errors.New("synthetic save failure"))
	checkA()
	if !session.failed {
		t.Fatal("failure not surfaced")
	}
	session.retry()
	<-session.queue.retry
	receive(2, nil)
	checkA()
	if len(b.pendingSearchOrders) != 0 {
		t.Fatal("latest success did not clear pending overlay")
	}
}
