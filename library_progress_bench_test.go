package main

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func pausedProgressFixture(t testing.TB, path string, pins int) (*browser, *playerWindow, time.Time) {
	t.Helper()
	r := routeFor(home + "watch/sm9")
	visit := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	p := &playerWindow{}
	p.recordWebSnapshot([]any{r.target, r.key, 41.0, true, 100.0, false}, r)
	l := library{History: []entry{{URL: r.link, Title: "Alpha", Kind: "動画", LastViewedAt: visit, PositionKnown: true, PositionSeconds: 40, DurationSeconds: 100}}}
	for i := range pins {
		l.Pins = append(l.Pins, entry{URL: fmt.Sprintf("%swatch/sm%d", home, i+1), Title: "Synthetic video", Kind: "動画"})
	}
	if err := saveLibrary(path, l); err != nil {
		t.Fatal(err)
	}
	b := &browser{player: p, libraryPath: path, data: l, librarySaves: &librarySaveSession{queue: newLibrarySaveQueue(path, nil)}}
	if !b.recordVideo(p, r.link, l.History[0].Title) || p.queuedHistoryVisit == nil {
		t.Fatal("the ordinary record-video handler did not queue a playback visit")
	}
	select {
	case result := <-b.librarySaves.queue.results:
		b.receiveLibrarySave(b.librarySaves, result)
		if result.err != nil || !result.changed || len(b.data.History) != 1 || !b.data.History[0].LastViewedAt.After(visit) {
			t.Fatalf("playback visit was not committed: %v", result.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("playback visit was not acknowledged")
	}
	return b, p, b.data.History[0].LastViewedAt
}

func samplePausedProgress(t testing.TB, b *browser, p *playerWindow, at time.Time, force bool) (librarySaveResult, bool) {
	t.Helper()
	if !b.recordPlaybackProgress(p, at, force) {
		t.Fatal("playback progress was rejected")
	}
	if b.librarySaves.pending == 0 {
		return librarySaveResult{}, false
	}
	select {
	case r := <-b.librarySaves.queue.results:
		b.receiveLibrarySave(b.librarySaves, r)
		return r, true
	case <-time.After(5 * time.Second):
		t.Fatal("playback progress was not acknowledged")
		return librarySaveResult{}, false
	}
}

func BenchmarkPausedProgressSamples(b *testing.B) {
	for _, count := range []int{0, 500} {
		b.Run(fmt.Sprintf("Pins%d", count), func(b *testing.B) {
			path := filepath.Join(b.TempDir(), "library.json")
			b.ReportAllocs()
			for b.Loop() {
				b.StopTimer()
				app, player, visit := pausedProgressFixture(b, path, count)
				b.StartTimer()
				var requests, changes int
				for i := range 121 {
					r, submitted := samplePausedProgress(b, app, player, visit.Add(time.Duration(i)*500*time.Millisecond), false)
					if submitted {
						requests++
						if r.err != nil {
							b.Fatal(r.err)
						}
						if r.changed {
							changes++
						}
					}
				}
				close(app.librarySaves.queue.stop)
				if requests != 5 || changes != 1 || app.data.History[0].PositionSeconds != 41 {
					b.Fatalf("unexpected playback synchronization: requests=%d changes=%d", requests, changes)
				}
			}
			b.ReportMetric(5, "transactions/op")
		})
	}
}
