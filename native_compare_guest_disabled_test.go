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
