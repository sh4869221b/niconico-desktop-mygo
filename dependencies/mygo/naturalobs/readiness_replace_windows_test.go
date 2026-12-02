package naturalobs

import (
	"encoding/json"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestReadinessReplacementWithDestinationOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "readiness.json")
	state := readinessState{path: path}
	state.Version = 4
	state.publishReadiness()
	if state.WriteError {
		t.Fatalf("initial receipt: %s (%d)", state.WriteErrorStage, state.WriteErrorCode)
	}
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	share := uint32(syscall.FILE_SHARE_READ | syscall.FILE_SHARE_WRITE | syscall.FILE_SHARE_DELETE)
	handle, err := syscall.CreateFile(name, syscall.GENERIC_READ, share, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	old := os.NewFile(uintptr(handle), path)
	defer old.Close()

	state.StableMedia = 123 // identifiable synthetic snapshot
	state.publishReadiness()
	if state.WriteError {
		t.Fatalf("replacement: %s (%d)", state.WriteErrorStage, state.WriteErrorCode)
	}
	var previous, current Readiness
	if err := json.NewDecoder(old).Decode(&previous); err != nil {
		t.Fatal(err)
	}
	readReadinessJSON(t, path, &current)
	if previous.StableMedia != 0 || current.StableMedia != 123 || previous.Ready || current.Ready {
		t.Fatalf("unexpected old or new snapshot: old=%d new=%d", previous.StableMedia, current.StableMedia)
	}
}
