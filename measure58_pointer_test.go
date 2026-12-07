package main

import (
	"image"
	"math"
	"slices"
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
	const start, target = 5500 * time.Millisecond, 566 * time.Second
	for _, tc := range []struct {
		mode   string
		paused bool
	}{{"drag", true}, {"drag", false}, {"click", true}} {
		name := tc.mode + "_playing"
		if tc.paused {
			name = tc.mode + "_paused"
		}
		t.Run(name, func(t *testing.T) {
			window, p, source := newNativeScrubTest(t, tc.paused)
			inset := readableAppTheme(ui.LightTheme()).Space(5) / 2
			bounds, found := window.Find("再生位置")
			if !found || bounds.W <= 2*inset {
				t.Fatal("native seek slider was not laid out")
			}
			events := seekPointerEvents58(tc.mode, start, target)
			var elapsed time.Duration
			for _, event := range events {
				window.Advance(event.after - elapsed)
				elapsed = event.after
				x, y := seekPointerPosition58(bounds, inset, false, event.position, source.Duration())
				switch event.kind {
				case "down":
					window.Press(ui.Point{X: x, Y: y}, 0)
				case "move":
					window.MoveTo(ui.Point{X: x, Y: y})
				case "up":
					preview, ok := p.native.scrub.Preview()
					previewLabel := formatPlaybackTime(time.Duration(preview*float64(time.Second))) + " / 10:00"
					if !ok || math.Abs(preview-target.Seconds()) > .01 || !window.HasText(previewLabel) {
						t.Fatalf("preview = %v (%t); display %v", preview, ok, window.Texts())
					}
					window.Release(ui.Point{X: x, Y: y})
				}
				if event.kind != "up" && len(source.seeks) != 0 {
					t.Fatal("preview issued a decoder seek while held")
				}
			}
			if len(source.seeks) != 1 || math.Abs((source.seeks[0]-target).Seconds()) > .01 {
				t.Fatalf("release seek = %v, want one near %v", source.seeks, target)
			}
			if p.native.stream.Paused() != tc.paused {
				t.Fatal("seeking changed playback intent")
			}
			window.MoveTo(ui.Point{X: bounds.X + bounds.W/2, Y: bounds.Y + bounds.H/2})
			if len(source.seeks) != 1 {
				t.Fatal("moving after release issued another seek")
			}
		})
	}
}

type nativeScrubTestSource struct {
	danmakuTestVideo
	seeks []time.Duration
}

func (*nativeScrubTestSource) Duration() time.Duration { return 600 * time.Second }
func (s *nativeScrubTestSource) Seek(d time.Duration) (time.Duration, error) {
	s.seeks = append(s.seeks, d)
	return d, nil
}

func newNativeScrubTest(t *testing.T, paused bool) (*ui.Tester, *playerWindow, *nativeScrubTestSource) {
	t.Helper()
	source := &nativeScrubTestSource{danmakuTestVideo: danmakuTestVideo{image.NewRGBA(image.Rect(0, 0, 40, 30))}}
	stream, err := ui.NewVideoPlayer(source)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stream.Close)
	if paused {
		stream.Pause()
	}
	p := &playerWindow{native: &nativePlayer{stream: stream, recorded: true, cancel: func() {}}}
	b := &browser{player: p}
	return ui.NewTester(func() { b.drawPlayer(p) }, 1000, 700), p, source
}

func TestNativeSeekPreviewCanceledByNewerInput(t *testing.T) {
	for _, action := range []string{"cancel", "blur", "replacement", "play", "seek", "keyboard"} {
		t.Run(action, func(t *testing.T) {
			window, p, source := newNativeScrubTest(t, true)
			r, found := window.Find("再生位置")
			if !found {
				t.Fatal("missing seek slider")
			}
			y := r.Y + r.H/2
			window.Press(ui.Point{X: r.X + r.W/4, Y: y}, 0)
			window.MoveTo(ui.Point{X: r.X + r.W/2, Y: y})
			preview, ok := p.native.scrub.Preview()
			if !ok || preview < 200 || len(source.seeks) != 0 {
				t.Fatalf("seek preview not isolated: %v %t, seeks %v", preview, ok, source.seeks)
			}
			var want []time.Duration
			switch action {
			case "cancel":
				window.CancelPress()
			case "blur":
				window.SetWindowActive(false)
				window.SetWindowActive(true)
			case "replacement":
				p.stopNative()
				_, next, replacement := newNativeScrubTest(t, true)
				p.native = next.native
				window.Frame()
				t.Cleanup(func() {
					if len(replacement.seeks) != 0 {
						t.Errorf("old release sought replacement stream: %v", replacement.seeks)
					}
				})
			case "play":
				window.Key(0, ui.KeySpace)
				if p.native.stream.Paused() {
					t.Fatal("Space did not start playback")
				}
			case "seek":
				p.native.seek(42*time.Second, "comment")
				want = []time.Duration{42 * time.Second}
			case "keyboard":
				window.Key(0, ui.KeyEnd)
				want = []time.Duration{source.Duration()}
			}
			window.Release(ui.Point{X: r.X + r.W*3/4, Y: y})
			if !slices.Equal(source.seeks, want) {
				t.Errorf("old release sought %v, want %v", source.seeks, want)
			}
			if _, pending := p.native.scrub.Preview(); pending {
				t.Error("canceled preview is still shown")
			}
		})
	}
}

func TestNativeSeekUsesReleasePositionAfterEarlierSeek(t *testing.T) {
	window, p, source := newNativeScrubTest(t, false)
	p.native.seek(42*time.Second, "comment")
	r, found := window.Find("再生位置")
	if !found {
		t.Fatal("missing seek slider")
	}
	y := r.Y + r.H/2
	window.Press(ui.Point{X: r.X + r.W/4, Y: y}, 0)
	window.MoveTo(ui.Point{X: r.X + r.W/2, Y: y})
	before, confirmed := p.native.stream.ConfirmedPosition()
	if !confirmed {
		t.Fatal("test did not start with a confirmed playback position")
	}
	// Leave the pointer stationary while the playback clock changes and
	// the view rebuilds. The decoder and handoff still follow real playback.
	for range 4 {
		window.Advance(250 * time.Millisecond)
		window.Frame()
	}
	after, confirmed := p.native.stream.ConfirmedPosition()
	preview, held := p.native.scrub.Preview()
	if !confirmed || after <= before || !held || preview < 200 || p.native.retryAt > after || p.native.retryAt < before {
		t.Fatalf("during preview: playback %v → %v, handoff %v, preview %.2f (%t)", before, after, p.native.retryAt, preview, held)
	}
	if !slices.Equal(source.seeks, []time.Duration{42 * time.Second}) {
		t.Fatalf("stationary held pointer issued decoder seeks: %v", source.seeks)
	}
	window.Release(ui.Point{X: r.X + r.W + 10, Y: y})
	if want := []time.Duration{42 * time.Second, source.Duration()}; !slices.Equal(source.seeks, want) {
		t.Errorf("seeks = %v, want earlier seek then actual clamped release %v", source.seeks, want)
	}
	if p.native.stream.Paused() {
		t.Error("new drag changed playing intent")
	}
}
