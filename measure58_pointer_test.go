package main

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

const pointerInterval58 = 100 * time.Millisecond

type seekPointerEvent58 struct {
	kind     string
	after    time.Duration
	position time.Duration
}

func seekPointerEvents58(mode string, start, target time.Duration) []seekPointerEvent58 {
	if mode == "click" {
		return []seekPointerEvent58{{"down", 0, target}, {"up", pointerInterval58, target}}
	}
	const moves = 19
	events := []seekPointerEvent58{{"down", 0, start}}
	for i := 1; i <= moves; i++ {
		events = append(events, seekPointerEvent58{"move", pointerInterval58 * time.Duration(i), start + (target-start)*time.Duration(i)/moves})
	}
	return append(events, seekPointerEvent58{"up", pointerInterval58 * (moves + 1), target})
}

func seekPointerPosition58(bounds ui.Rect, inset float32, rtl bool, at, duration time.Duration) (x, y float32) {
	fraction := float32(float64(at) / float64(duration))
	if rtl {
		fraction = 1 - fraction
	}
	return bounds.X + inset + fraction*(bounds.W-2*inset), bounds.Y + bounds.H/2
}

func TestMeasure58PointerSequenceUsesNativeSeekSlider(t *testing.T) {
	const start, target, duration = 5500 * time.Millisecond, 566 * time.Second, 600 * time.Second
	for _, mode := range []string{"drag", "click"} {
		t.Run(mode, func(t *testing.T) {
			current := start
			var seeks []time.Duration
			var inset float32
			window := ui.NewTester(func(c *ui.Context) {
				inset = c.Theme().Space(5) / 2
				ui.Row(c).FillWidth().Children(func() {
					if at, changed := drawNativeSeekSlider(c, current, duration, false); changed {
						current = at
						seeks = append(seeks, at)
					}
				})
			}, 1000, 120)
			bounds, found := window.Find("再生位置")
			if !found || bounds.W <= 2*inset {
				t.Fatal("native seek slider was not laid out")
			}
			events := seekPointerEvents58(mode, start, target)
			var elapsed time.Duration
			for _, event := range events {
				window.Advance(event.after - elapsed)
				elapsed = event.after
				x, y := seekPointerPosition58(bounds, inset, false, event.position, duration)
				switch event.kind {
				case "down":
					window.Press(x, y)
				case "move":
					window.Move(x, y)
				case "up":
					window.Release(x, y)
				}
			}
			distinct := make(map[time.Duration]bool)
			for _, at := range seeks {
				distinct[at] = true
			}
			if mode == "drag" && (elapsed != 2*time.Second || len(distinct) < 19) || mode == "click" && len(distinct) != 1 {
				t.Fatalf("%s held for %s and produced %d distinct seek targets (%d callbacks)", mode, elapsed, len(distinct), len(seeks))
			}
			if math.Abs((current - target).Seconds()) > .01 {
				t.Fatalf("final slider target = %v, want %v", current, target)
			}
			beforeReleaseMove := len(seeks)
			window.Move(bounds.X+bounds.W/2, bounds.Y+bounds.H/2)
			if len(seeks) != beforeReleaseMove {
				t.Fatal("moving after release issued another seek")
			}
		})
	}
}
