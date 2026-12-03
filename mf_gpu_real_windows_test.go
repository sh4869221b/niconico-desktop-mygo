//go:build amd64 && mygo_mfgpudiag && !mygo_measure58 && !mygo_measure60

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMFGPURealStartupReservation(t *testing.T) {
	for _, name := range []string{"MYGO_UNCAPPED", "MYGO_GPU"} {
		t.Setenv(name, "")
	}
	if got, err := configureMFGPUReal(nil, home); err != nil || got != home || activeMFGPUReal != nil {
		t.Fatal("ordinary executable entry enabled diagnostics")
	}
	path := filepath.Join(t.TempDir(), "receipt.json")
	if err := os.WriteFile(path, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{mfGPURealFlag, "gpu", "short", path}
	if _, err := configureMFGPUReal(args, home); err == nil || activeMFGPUReal != nil {
		t.Fatal("existing receipt was accepted")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "existing" {
		t.Fatal("existing receipt was modified")
	}
	path = filepath.Join(filepath.Dir(path), "new.json")
	args[3] = path
	if got, err := configureMFGPUReal(args, home); err != nil || got != home+"watch/so41178183" || activeMFGPUReal == nil {
		t.Fatal("valid startup did not select the fixed public detail")
	}
	t.Cleanup(func() {
		if activeMFGPUReal != nil {
			activeMFGPUReal.file.Close()
			activeMFGPUReal = nil
		}
	})
	if err := finishMFGPUReal(nil); err == nil || activeMFGPUReal != nil {
		t.Fatal("closing before playback did not produce a failing diagnostic result")
	}
}
