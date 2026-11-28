//go:build windows && (amd64 || arm64)

package windows

import (
	"testing"

	"github.com/egoist/mygo/internal/platform"
)

func TestRestoreStateBoundsWithMissingDisplay(t *testing.T) {
	primary := screenDisplay{
		bounds: platform.Rect{Width: 1920, Height: 1080},
		work:   platform.Rect{Width: 1920, Height: 1000},
		dpi:    96,
	}
	secondary := screenDisplay{
		bounds: platform.Rect{X: -1600, Width: 1600, Height: 1000},
		work:   platform.Rect{X: -1600, Width: 1600, Height: 960},
		dpi:    144,
	}
	saved := platform.Rect{X: -1500, Y: 70, Width: 1200, Height: 750}
	size := platform.Size{Width: 800, Height: 500}
	if restored, ok := restoreStateBounds(saved, size, []screenDisplay{primary, secondary}); !ok || restored != saved {
		t.Fatalf("with both displays: restored %v, ok=%t, want %v", restored, ok, saved)
	}
	if restored, ok := restoreStateBounds(saved, size, []screenDisplay{primary}); ok {
		t.Fatalf("with the secondary display absent: accepted unreachable bounds %v", restored)
	}
	underTaskbar := platform.Rect{X: 100, Y: 1000, Width: size.Width, Height: size.Height}
	if restored, ok := restoreStateBounds(underTaskbar, size, []screenDisplay{primary}); ok {
		t.Fatalf("with only the taskbar overlapping: accepted unreachable bounds %v", restored)
	}
}
