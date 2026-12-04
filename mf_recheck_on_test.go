//go:build windows && mygo_mf_stage_diag && mygo_mf_stage_recheck

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestMFRecheckIsolatedSettingsAndClosedReceipt(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("MYGO_MF_STAGE_REPORT", "")
	t.Setenv("MYGO_MF_RECHECK_SCENARIO", "1")
	var s mfRecheckScenario
	if code := s.configure(nil); code != 0 {
		t.Fatalf("configure: %d", code)
	}
	dir := s.settingsDir()
	b := &browser{playMode: webPlayback, historySettingsPath: "existing-history.json"}
	s.applySettings(b)
	if b.playMode != nativePlayback || b.nativeQuality != qualityHigh || b.canRecordHistory() ||
		b.nativeDisplay.Danmaku != "show" || s.stateKey("player") != "" {
		t.Fatal("ordinary preferences not isolated")
	}
	// Exercise the regular history entry point with the isolated settings.
	b.libraryPath = filepath.Join(dir, "library.json")
	b.player = &playerWindow{}
	b.recordVideo(b.player, recheckTarget, "synthetic")
	stored, err := loadLibrary(b.libraryPath)
	if err != nil || len(stored.History) != 0 || len(b.data.History) != 0 {
		t.Fatal("the scenario created a watch record")
	}
	var second mfRecheckScenario
	if code := second.configure(nil); code != 3 {
		t.Fatal("reserved receipt could be overwritten")
	}
	if code := s.appReturned(false); code != 1 {
		t.Fatalf("premature app close: %d", code)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("isolated preferences left after shutdown")
	}
	data, err := os.ReadFile("mygo-mf-recheck-scenario.json")
	var receipt mfRecheckReceipt
	if err != nil || json.Unmarshal(data, &receipt) != nil || receipt.Outcome != "app-closed-before-limit" {
		t.Fatal("missing terminal receipt")
	}
	if err := os.Remove("mygo-mf-recheck-scenario.json"); err != nil {
		t.Fatal("receipt was left open")
	}
}
