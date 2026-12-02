package naturalobs

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestReadinessTempFailureRemainsStickyInFinalCapture(t *testing.T) {
	dir := t.TempDir()
	receipt := filepath.Join(dir, "missing", "readiness.json")
	capture := filepath.Join(dir, "capture.json")
	t.Setenv("MYGO_COMPARE_PURPOSE", "preflight")
	t.Setenv("MYGO_READINESS_PATH", receipt)
	if err := Start("phases", capture); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = Stop() })
	live.diagnostic.heartbeat(live, true)
	if err := os.Mkdir(filepath.Dir(receipt), 0700); err != nil {
		t.Fatal(err)
	}
	if err := Stop(); err != nil {
		t.Fatal(err)
	}

	var final struct{ Readiness Readiness }
	readReadinessJSON(t, capture, &final)
	var published Readiness
	readReadinessJSON(t, receipt, &published)
	for _, got := range []Readiness{published, final.Readiness} {
		if !got.WriteError || got.WriteErrorStage != "write-temp" || got.WriteErrorCode == 0 || got.Ready {
			t.Fatalf("error=%t stage=%q code=%d ready=%t", got.WriteError, got.WriteErrorStage, got.WriteErrorCode, got.Ready)
		}
	}
}

func readReadinessJSON(t *testing.T, path string, into any) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, into); err != nil {
		t.Fatal(err)
	}
}

func TestReadinessFinalReplaceFailureInCapture(t *testing.T) {
	dir := t.TempDir()
	receipt := filepath.Join(dir, "readiness.json")
	if err := os.Mkdir(receipt, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(receipt, "sentinel"), []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	capture := filepath.Join(dir, "capture.json")
	t.Setenv("MYGO_COMPARE_PURPOSE", "preflight")
	t.Setenv("MYGO_READINESS_PATH", receipt)
	if err := Start("phases", capture); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = Stop() })
	if err := Stop(); err != nil {
		t.Fatal(err)
	}
	var final struct{ Readiness Readiness }
	readReadinessJSON(t, capture, &final)
	r := final.Readiness
	if !r.WriteError || r.WriteErrorStage != "replace" || r.WriteErrorCode == 0 || r.Ready {
		t.Fatalf("error=%t stage=%q code=%d ready=%t", r.WriteError, r.WriteErrorStage, r.WriteErrorCode, r.Ready)
	}
}
