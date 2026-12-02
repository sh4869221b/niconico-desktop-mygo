//go:build !mygo_compare_native_ui

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNativeGuestDisabledWithoutDiagnosticTag(t *testing.T) {
	b := &browser{nativeComparisonUI: true}
	dir := filepath.Join(t.TempDir(), "unused")
	if err := b.configureNativeGuest([]string{"--diagnostic-guest-play", "sm12345", "--diagnostic-run-dir", dir,
		"--diagnostic-auto-geometry"}); err != nil || b.nativeGuest != nil || b.nativeGeometry != nil {
		t.Fatal("ordinary build enabled guest playback or geometry receipt")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("ordinary build created a guest run directory")
	}
}
