package main

import (
	"image"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type longSeekVideo struct{ danmakuTestVideo }

const longSeekDuration = 2*time.Hour + 2*time.Second

func (longSeekVideo) Duration() time.Duration                     { return longSeekDuration }
func (longSeekVideo) Seek(d time.Duration) (time.Duration, error) { return d, nil }

func TestLongVideoSeekKeys(t *testing.T) {
	s, err := ui.NewVideoPlayer(longSeekVideo{danmakuTestVideo{image.NewRGBA(image.Rect(0, 0, 40, 30))}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.Pause()
	n := &nativePlayer{stream: s, recorded: true}
	p := &playerWindow{native: n}
	b := &browser{}
	v := ui.NewTester(func() { b.drawPlayer(p) }, 960, 560)
	if err := v.Click("再生位置"); err != nil {
		t.Fatal(err)
	}
	v.Key(0, ui.KeyHome)
	for _, step := range []struct {
		key  ui.Key
		want time.Duration
	}{
		{ui.KeyRight, 5 * time.Second}, {ui.KeyRight, 10 * time.Second}, {ui.KeyLeft, 5 * time.Second},
		{ui.KeyPageUp, 35 * time.Second}, {ui.KeyPageDown, 5 * time.Second}, {ui.KeyHome, 0},
		{ui.KeyLeft, 0}, {ui.KeyEnd, longSeekDuration}, {ui.KeyRight, longSeekDuration},
	} {
		v.Key(0, step.key)
		if s.Position() != step.want {
			t.Fatalf("key %v: got %s, want %s", step.key, s.Position(), step.want)
		}
		if s.Playing() {
			t.Fatal("seek resumed paused video")
		}
	}
}

func TestSeekKeysKeepFractionalPointerOffset(t *testing.T) {
	seconds := ui.NewSignal(123.45)
	var scrub ui.SliderScrub
	v := ui.NewTester(func() {
		// TODO(mygo 1.0): ui.Slider takes a signal in 1.0, not a pointer: keep seconds in a *ui.Signal and pass it
		// TODO(mygo 1.0): .KeyboardStep is not in 1.0: see docs/ui/migration.md
		ui.ScrubSlider(seconds, 0, 7200, &scrub, 5, 30, func() {
			if at, ok := scrub.Commit(); ok {
				seconds.Set(at)
			}
		}).Label("seek")
	}, 500, 80)
	v.Key(0, ui.KeyTab)
	v.Key(0, ui.KeyRight)
	if math.Abs(seconds.Peek()-128.45) > 1e-9 {
		t.Fatalf("relative seek snapped fractional time: %f", seconds.Peek())
	}
	v.Key(0, ui.KeyPageUp)
	if math.Abs(seconds.Peek()-158.45) > 1e-9 {
		t.Fatalf("large seek snapped fractional time: %f", seconds.Peek())
	}
}

func TestSeekPointerRemainsContinuous(t *testing.T) {
	seconds := ui.NewSignal(0.0)
	var scrub ui.SliderScrub
	v := ui.NewTester(func() {
		// TODO(mygo 1.0): ui.Slider takes a signal in 1.0, not a pointer: keep seconds in a *ui.Signal and pass it
		// TODO(mygo 1.0): .KeyboardStep is not in 1.0: see docs/ui/migration.md
		ui.ScrubSlider(seconds, 0, 7200, &scrub, 5, 30, func() {
			if at, ok := scrub.Commit(); ok {
				seconds.Set(at)
			}
		}).Label("seek").Style(style.Width(500))
	}, 500, 80)
	r, ok := v.Find("seek")
	if !ok {
		t.Fatal("missing slider")
	}
	v.ClickAt(ui.Point{X: r.X + r.W*0.4137, Y: r.Y + r.H/2})
	if seconds.Peek() <= 0 || seconds.Peek() >= 7200 || seconds.Peek() == float64(int(seconds.Peek()/5))*5 {
		t.Fatalf("pointer position was snapped: %f", seconds.Peek())
	}
}
