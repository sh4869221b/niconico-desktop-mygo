package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInitialPageUsesOnlyFirstNavigationArgument(t *testing.T) {
	const watch = home + "watch/sm9?from=42"
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, home},
		{[]string{"sm9"}, home},
		{[]string{"https://example.com", watch}, home},
		{[]string{"http://www.nicovideo.jp/watch/sm9"}, home},
		{[]string{watch, home}, watch},
	} {
		if got := initialPage(tc.args); got != tc.want {
			t.Errorf("initialPage(%q) = %q, want %q", tc.args, got, tc.want)
		}
	}
}

func TestStartupSettingsRemainIndependent(t *testing.T) {
	if b := newBrowser(""); b.storeWarning == "" || b.playbackPath != "" || b.playMode != webPlayback || !b.showLibrary || b.index != -1 || b.nativeVolume != defaultNativeVolume {
		t.Fatal("missing config directory must keep defaults and avoid relative writes")
	}
	dir := t.TempDir()
	profile := filepath.Join(dir, "NiconicoDesktopMyGo")
	b := newBrowser(dir)
	if b.playMode != webPlayback || b.playbackBlocked || b.storeWarning != "" || b.historyDisabled || b.ngReadWarning != "" {
		t.Fatal("a fresh profile must use the normal defaults")
	}
	if _, err := os.Stat(profile); !os.IsNotExist(err) {
		t.Fatal("startup modified the profile")
	}
	if err := os.Mkdir(profile, 0700); err != nil {
		t.Fatal(err)
	}
	data := map[string]string{
		"playback.json":       "{",
		"library.json":        "null",
		"history.json":        "{}",
		"comment-ng.json":     "{",
		"native-audio.json":   `{"volume":23,"muted":true}`,
		"native-display.json": `{"danmakuFPS":120,"hideHeatmap":true}`,
		"layout.json":         `{"showLibrary":false}`,
	}
	for name, contents := range data {
		if err := os.WriteFile(filepath.Join(profile, name), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	b = newBrowser(dir)
	if b.nativeVolume != 23 || !b.nativeMuted || b.nativeDisplay.DanmakuFPS != 120 || !b.nativeDisplay.HideHeatmap || b.showLibrary {
		t.Fatal("one invalid file discarded unrelated settings")
	}
	if !b.playbackBlocked || b.playMode != webPlayback || b.storeWarning == "" || !b.historyDisabled || b.historySettingsErr == nil || b.ngReadWarning == "" {
		t.Fatal("failed reads did not preserve storage and privacy guards")
	}
	b.changePlayback(nativePlayback)
	b.pinCurrent()
	for name, contents := range data {
		if got, err := os.ReadFile(filepath.Join(profile, name)); err != nil || string(got) != contents {
			t.Fatalf("%s overwritten, got %q (%v)", name, got, err)
		}
	}
}

func TestShutdownRevokesOwnershipBeforeCancellation(t *testing.T) {
	stop := make(chan struct{})
	b := &browser{librarySaves: &librarySaveSession{queue: &librarySaveQueue{stop: stop}}}
	calls := 0
	cancel := func() {
		if !b.closed {
			t.Error("still accepting work during shutdown")
		}
		calls++
	}
	b.loginCancel, b.cancel = cancel, cancel
	b.shutdown(cancel)
	b.shutdown(cancel)
	if calls != 3 || b.epoch != 1 || b.submitLibrarySave(librarySaveRequest{}) {
		t.Fatalf("shutdown callbacks %d, epoch %d", calls, b.epoch)
	}
	select {
	case <-stop:
	default:
		t.Fatal("library worker still running")
	}
}
