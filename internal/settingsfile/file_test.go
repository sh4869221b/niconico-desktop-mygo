package settingsfile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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
