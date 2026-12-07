package ui

import (
	"testing"

	"github.com/egoist/mygo/internal/platform"
	"github.com/egoist/mygo/style"
)

func TestScrubSliderPreservesAccessibilityAdjustment(t *testing.T) {
	for _, tc := range []struct {
		value, want float64
		action      platform.AccessActionKind
	}{{20, 25, platform.AccessIncrement}, {20, 15, platform.AccessDecrement}, {100, 100, platform.AccessIncrement}} {
		value := NewSignal(tc.value)
		var scrub SliderScrub
		var sliderID nodeID
		window := NewTester(func() {
			slider := ScrubSlider(value, 0, 100, &scrub, 5, 30, nil).Style(style.Width(400)).Label("seek")
			sliderID = slider.id
		}, 400, 100)
		r, ok := window.Find("seek")
		if !ok || sliderID == 0 {
			t.Fatal("missing slider")
		}
		x, y := r.X+r.W/2, r.Y+r.H/2
		window.Press(Point{X: x, Y: y}, 0)
		if _, ok := scrub.Preview(); !ok || value.Peek() != tc.value {
			t.Fatalf("pointer changed accessible value during preview: %v", value.Peek())
		}
		if info, found := window.AccessByRole(RoleSlider, "seek"); !found || info.Now != tc.value || info.Step != 5 {
			t.Fatalf("slider range changed during preview: %+v", info)
		}
		window.send(platform.SurfaceEvent{Kind: platform.AccessAction, ID: uint64(sliderID), Action: tc.action})
		window.Release(Point{X: x, Y: y})
		if value.Peek() != tc.want {
			t.Errorf("accessibility action set %v, want %v", value.Peek(), tc.want)
		}
		if _, pending := scrub.Commit(); pending {
			t.Error("release committed an older preview after accessibility action")
		}
	}
}

func TestScrubSliderCommitsOnlyOnRelease(t *testing.T) {
	value := NewSignal(25.0)
	var scrub SliderScrub
	var commits []float64
	window := NewTester(func() {
		ScrubSlider(value, 0, 100, &scrub, 5, 30, func() {
			if at, ok := scrub.Commit(); ok {
				commits = append(commits, at)
			}
		}).Style(style.Width(400)).Label("seek")
	}, 400, 100)
	r, ok := window.Find("seek")
	if !ok {
		t.Fatal("seek slider missing")
	}
	y := r.Y + r.H/2
	start := Point{X: r.X + r.W/2, Y: y}
	end := Point{X: r.X + r.W - knobW/2, Y: y}
	window.Press(start, 0)
	if len(commits) != 0 || value.Peek() != 25 {
		t.Fatal("press committed the seek")
	}
	window.CancelPress()
	window.Release(end)
	if len(commits) != 0 {
		t.Fatal("canceled gesture committed")
	}
	window.Press(start, 0)
	window.Release(end)
	if len(commits) != 1 || commits[0] != 100 {
		t.Fatalf("commits = %v, want just the release at 100", commits)
	}
}
