package ui

import (
	"testing"

	"github.com/egoist/mygo/internal/platform"
)

func TestScrubSliderPreservesAccessibilityAdjustment(t *testing.T) {
	for _, tc := range []struct {
		value, want float64
		action      platform.AccessActionKind
	}{{20, 25, platform.AccessIncrement}, {20, 15, platform.AccessDecrement}, {100, 100, platform.AccessIncrement}} {
		value := tc.value
		var scrub SliderScrub
		var sliderID uint64
		window := NewTester(func(c *Context) {
			slider := ScrubSlider(c, &value, 0, 100, &scrub).Width(400).Label("seek").KeyboardStep(5, 30)
			sliderID = slider.ID()
		}, 400, 100)
		r, ok := window.Find("seek")
		if !ok || sliderID == 0 {
			t.Fatal("missing slider")
		}
		x, y := r.X+r.W/2, r.Y+r.H/2
		window.Press(x, y)
		if _, ok := scrub.Preview(); !ok || value != tc.value {
			t.Fatalf("pointer changed accessible value during preview: %v", value)
		}
		if info, found := window.AccessByRole(RoleSlider, "seek"); !found || info.Now != tc.value || info.Step != 5 {
			t.Fatalf("slider range changed during preview: %+v", info)
		}
		window.send(platform.SurfaceEvent{Kind: platform.AccessAction, ID: sliderID, Action: tc.action})
		window.Release(x, y)
		if value != tc.want {
			t.Errorf("accessibility action set %v, want %v", value, tc.want)
		}
		if _, pending := scrub.Commit(); pending {
			t.Error("release committed an older preview after accessibility action")
		}
	}
}
