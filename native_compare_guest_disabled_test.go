//go:build !mygo_compare_native_ui || !mygo_mf_stall_observer || mygo_mf_stall_fixture

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNativeGuestDisabledWithoutDiagnosticTag(t *testing.T) {
	b := &browser{nativeComparisonUI: true}
	dir := filepath.Join(t.TempDir(), "unused")
	for _, id := range []string{"sm22327294", "sm22519437"} {
		if err := b.configureNativeGuest([]string{"--diagnostic-guest-play", id, "--diagnostic-run-dir", dir}); err != nil || b.nativeGuest != nil {
			t.Fatal("ordinary build enabled guest playback")
		}
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("ordinary build created a guest run directory")
	}
}

func TestNativeSignedInDisabledWithoutDiagnosticTag(t *testing.T) {
	path := filepath.Join(t.TempDir(), "unused.json")
	t.Setenv("MYGO_MF_SIGNED_IN_REPORT", path)
	b := &browser{nativeComparisonUI: true, loginState: loginAuthenticated}
	if err := b.configureNativeSignedIn(nil); err != nil || b.nativeSignedIn != nil {
		t.Fatal("ordinary build enabled signed-in observation")
	}
	if err := b.configureNativeSignedIn([]string{"--diagnostic-signed-in-play", "so41178183"}); err != nil ||
		b.nativeSignedIn != nil || b.nativeSignedInInitialTarget(home) != home {
		t.Fatal("ordinary build accepted the diagnostic startup target")
	}
	if quality, ok := b.nativeSignedInLaunchQuality(1, routeFor(home+"watch/so41178183"), nativePlayback); !ok || quality != qualityAuto {
		t.Fatal("ordinary build changed initial playback quality")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("ordinary build created a report")
	}
}
