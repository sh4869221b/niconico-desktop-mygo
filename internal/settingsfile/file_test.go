package settingsfile

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
)

func TestMissingSettingsOnlyAtOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	var value struct{ RecordHistory bool }
	if err := ReadJSON(path, &value); !errors.Is(err, ErrMissing) {
		t.Fatalf("opening absent settings returned %v, want ErrMissing", err)
	}

	// A filesystem can report the same cause when reading an already open file.
	readErr := &os.PathError{Op: "read", Path: path, Err: os.ErrNotExist}
	err := decodeJSON(iotest.ErrReader(readErr), &value)
	if !errors.Is(err, readErr) || errors.Is(err, ErrMissing) {
		t.Fatalf("reading opened settings returned %v, want the read error", err)
	}
}

func TestReadJSONRequiresOneCompleteDocumentWithinLimit(t *testing.T) {
	const doc = `{"enabled":true}`
	full := doc + strings.Repeat(" ", 4096-len(doc))
	for _, tc := range []struct {
		name, data string
		valid      bool
	}{
		{"exactly 4 KiB", full, true},
		{"extra whitespace beyond limit", full + " ", false},
		{"second JSON value", doc + "{}", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "setting.json")
			if err := os.WriteFile(path, []byte(tc.data), 0600); err != nil {
				t.Fatal(err)
			}
			var value struct{ Enabled bool }
			err := ReadJSON(path, &value)
			if (err == nil) != tc.valid || tc.valid && !value.Enabled {
				t.Fatalf("decoded %+v, error %v", value, err)
			}
		})
	}
}
