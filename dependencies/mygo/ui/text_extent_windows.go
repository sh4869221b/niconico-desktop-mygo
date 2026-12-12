//go:build amd64 || arm64

package ui

import "github.com/egoist/mygo/internal/text"

// CanMeasureSystemTextApart reports whether the app is using system fonts only.
func CanMeasureSystemTextApart() bool { return text.CanIsolateSystemFonts() }

// MeasureSystemTextApart supplies a goroutine-owned, extent-only shaper.
// Use it with explicit system font and language settings. Call close on the
// owning goroutine after use; the measured extents contain no native objects.
func MeasureSystemTextApart() (extent func(string, Font, float32, bool) (float32, float32), close func()) {
	s, close := text.IsolatedSystemFonts()
	if s == nil {
		return nil, nil
	}
	return func(content string, font Font, width float32, centered bool) (float32, float32) {
		return measureTextExtent(s, content, font, width, centered)
	}, close
}
