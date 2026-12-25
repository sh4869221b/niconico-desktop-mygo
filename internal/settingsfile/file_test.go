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

func TestWriteObservedStages(t *testing.T) {
	for _, fail := range []string{"write", "sync", "close", "rename", ""} {
		name := fail
		if name == "" {
			name = "success"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "library.json")
			if err := Write(path, []byte("old")); err != nil {
				t.Fatal(err)
			}
			injected := errors.New("injected failure")
			var stages []string
			err := WriteObserved(path, ".library-*.tmp", []byte("new"), func(stage string, action func() error) error {
				stages = append(stages, stage)
				if stage == fail {
					return injected
				}
				return action()
			})
			want := "new"
			order := "write sync close rename"
			if fail != "" {
				if !errors.Is(err, injected) {
					t.Fatalf("lost error during %s: %v", fail, err)
				}
				want = "old"
				before, _, _ := strings.Cut(order, fail)
				order = before + fail
			} else if err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(stages, " "); got != order {
				t.Fatalf("stages %q, want %q", got, order)
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != want {
				t.Fatalf("replacement: %q, %v", got, err)
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
				t.Fatalf("unexpected staging files: %v, %v", entries, err)
			}
		})
	}
}
