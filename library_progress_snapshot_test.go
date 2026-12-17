package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sh4869221b/niconico-desktop-mygo/internal/settingsfile"
)

func TestPausedProgressReusesOnlyTheExactFileAndVisit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.json")
	b, p, visit := pausedProgressFixture(t, path, 500)
	defer close(b.librarySaves.queue.stop)
	var requests, changes, reused int
	for i := range 121 {
		if result, submitted := samplePausedProgress(t, b, p, visit.Add(time.Duration(i)*500*time.Millisecond), false); submitted {
			requests++
			if result.err != nil {
				t.Fatal(result.err)
			}
			if result.unchangedSnapshot {
				reused++
			}
			if result.changed {
				changes++
			}
		}
	}
	if requests != 5 || changes != 1 || reused != 3 || b.data.History[0].PositionSeconds != 41 {
		t.Fatalf("requests=%d changes=%d reused=%d", requests, changes, reused)
	}
	b.navigation = []screenRoute{routeFor(home)}
	b.history, b.showLibrary, b.closeHelpAcknowledged = true, true, true
	view := ui.NewTester(b.draw, 850, 740)
	if b.watchedLibrary.list == nil || !view.HasText(libraryEntryLabel(b.data.History[0], true)) {
		t.Fatal("the sidebar did not expose the stored history")
	}
	revision := b.libraryListRevision.Peek()
	result, _ := samplePausedProgress(t, b, p, visit.Add(75*time.Second), false)
	if result.err != nil || !result.unchangedSnapshot || b.libraryListRevision.Peek() != revision {
		t.Fatal("an identical save invalidated the rendered sidebar list")
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestPausedProgressExternalWriter$")
	cmd.Env = append(os.Environ(), "MYGO_TEST_PROGRESS_LIBRARY="+path)
	if body, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("second process write failed: %v\n%s", err, body)
	}
	after, err := os.Stat(path)
	if err != nil || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		t.Fatalf("second writer changed the test's file size or mtime: %v", err)
	}
	result, _ = samplePausedProgress(t, b, p, visit.Add(90*time.Second), false)
	if result.err != nil || result.unchangedSnapshot || result.changed || b.data.History[0].Title != "Bravo" || b.libraryListRevision.Peek() == revision {
		t.Fatal("a same-size, same-mtime edit was not published")
	}
	view.Frame()
	if !view.HasText(libraryEntryLabel(b.data.History[0], true)) {
		t.Fatal("the sidebar did not render the external edit")
	}
	p.playedPosition.seconds = 42
	if result, _ := samplePausedProgress(t, b, p, visit.Add(91*time.Second), true); result.err != nil || !result.changed || b.data.History[0].PositionSeconds != 42 {
		t.Fatal("the final position was not saved")
	}
	// A later visit to the same video is a distinct history row.
	current := b.data
	current.History[0].LastViewedAt = visit.Add(time.Minute)
	current.History[0].PositionSeconds = 5
	if err := saveLibrary(path, current); err != nil {
		t.Fatal(err)
	}
	if result, _ := samplePausedProgress(t, b, p, visit.Add(106*time.Second), false); result.err != nil || result.unchangedSnapshot || result.changed || b.data.History[0].PositionSeconds != 5 {
		t.Fatal("a sample for an earlier visit changed the later one")
	}
}

func TestPausedProgressExternalWriter(t *testing.T) {
	path := os.Getenv("MYGO_TEST_PROGRESS_LIBRARY")
	if path == "" {
		t.Skip("subprocess helper")
	}
	if err := settingsfile.WithLock(path, func() error {
		before, err := os.Stat(path)
		if err != nil {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !bytes.Contains(raw, []byte(`"Alpha"`)) {
			t.Fatal("the seed title is missing")
		}
		if err := settingsfile.Write(path, bytes.Replace(raw, []byte(`"Alpha"`), []byte(`"Bravo"`), 1)); err != nil {
			return err
		}
		return os.Chtimes(path, before.ModTime(), before.ModTime())
	}); err != nil {
		t.Fatal(err)
	}
}

func TestProgressSnapshotBoundAndEmptyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.json")
	b, p, visit := pausedProgressFixture(t, path, 0)
	defer close(b.librarySaves.queue.stop)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(raw, bytes.Repeat([]byte{' '}, maxProgressSnapshotBytes)...), 0600); err != nil {
		t.Fatal(err)
	}
	p.playedPosition.seconds = 40
	for i := range 2 {
		result, _ := samplePausedProgress(t, b, p, visit.Add(time.Duration(i)*historyProgressInterval), false)
		if result.err != nil || result.unchangedSnapshot || result.changed {
			t.Fatal("a large response was cached or changed")
		}
	}
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if result, _ := samplePausedProgress(t, b, p, visit.Add(2*historyProgressInterval), false); result.err == nil || result.unchangedSnapshot {
		t.Fatal("an invalid empty file was accepted")
	}
}
