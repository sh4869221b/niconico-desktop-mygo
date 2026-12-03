//go:build mygo_frameserver

package video

import (
	"image/color"
	"testing"
	"time"

	"github.com/egoist/mygo/internal/media"
	"github.com/egoist/mygo/ui"
)

func TestFrameServerPreviewIsBoundedAndInvalidated(t *testing.T) {
	var preview frameServerPreview
	start := time.Unix(1, 0)
	first := frameServerSample{state: media.Ready, duration: time.Minute, confirmedAt: 2 * time.Second,
		confirmed: true, playing: true, taken: start}
	next := first
	next.taken = start.Add(16 * time.Millisecond)
	next.confirmedAt += 16 * time.Millisecond
	preview.sample(0, first)
	if _, ok := preview.estimate(start); ok {
		t.Fatal("a single sample cannot establish recent clock motion")
	}
	preview.sample(0, next)
	if got, ok := preview.estimate(next.taken.Add(200 * time.Millisecond)); !ok || got != 2216*time.Millisecond {
		t.Fatalf("wrong drawing estimate during a 200 ms hold: %v %t", got, ok)
	}
	if _, ok := preview.estimate(next.taken.Add(frameServerPreviewLifetime + time.Nanosecond)); ok {
		t.Fatal("expired clock used for drawing")
	}
	preview.invalidate()
	preview.sample(0, next)
	if _, ok := preview.estimate(next.taken); ok {
		t.Fatal("old sample resurrected a clock after a control or callback")
	}
	for _, change := range []func(*frameServerSample){
		func(s *frameServerSample) { s.playing = false },
		func(s *frameServerSample) { s.state = media.Buffering },
		func(s *frameServerSample) { s.confirmed = false },
		func(s *frameServerSample) { s.confirmedAt = first.confirmedAt },
	} {
		preview = frameServerPreview{}
		preview.sample(0, first)
		sample := next
		change(&sample)
		preview.sample(0, sample)
		if _, ok := preview.estimate(next.taken); ok {
			t.Fatal("invalid anchor permitted a clock estimate")
		}
	}
	next.duration = next.confirmedAt + 30*time.Millisecond
	preview = frameServerPreview{}
	preview.sample(0, first)
	preview.sample(0, next)
	if got, ok := preview.estimate(next.taken.Add(100 * time.Millisecond)); !ok || got != next.duration {
		t.Fatal("an estimate ran past the generated clip")
	}
}

type ownedPictureTestBackend struct{ *testFrameBackend }

func (e ownedPictureTestBackend) Frame(now time.Time) (media.Picture, bool, bool) {
	pic, changed, ok := e.testFrameBackend.Frame(now)
	if ok {
		pic.W, pic.H = 1, 1
	}
	return pic, changed, ok
}

func TestFrameServerOwnedPictureAndGeneration(t *testing.T) {
	e := &testFrameBackend{
		requests: make(chan testFrameRequest, 1),
		unblock:  make(chan struct{}),
		width:    1,
	}
	s := startFrameServer(func(<-chan struct{}) (frameServerBackend, error) { return ownedPictureTestBackend{e}, nil }, true)
	t.Cleanup(func() {
		_ = s.Close()
		close(e.unblock)
		select {
		case <-s.done:
		case <-time.After(3 * time.Second):
			t.Error("worker did not drain")
		}
	})

	s.Frame(time.Now())
	first := readFrameRequest(t, e)
	first.picture <- true
	waitFrameServer(t, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.pending.picture.RGBA != nil || s.shown.picture.RGBA != nil
	})
	shown, changed, ok := s.Frame(time.Now())
	if !ok || !changed || shown.Surface != nil || len(shown.RGBA(nil)) != 4 {
		t.Fatal("worker-owned texture or missing pixel buffer crossed to the UI")
	}
	before := shown.RGBA(nil)
	before[0] = 99
	if shown.RGBA(nil)[0] == 99 {
		t.Fatal("UI changed the published immutable picture")
	}
	inflight := readFrameRequest(t, e)
	s.Seek(2 * time.Second)
	still, changed, ok := s.Frame(time.Now())
	if !ok || changed || still.RGBA(nil)[0] != shown.RGBA(nil)[0] {
		t.Fatal("held result or blank image replaced the previous picture")
	}
	inflight.picture <- true
	next := readFrameRequest(t, e)
	s.mu.Lock()
	oldPending := s.pending.picture.RGBA != nil
	s.mu.Unlock()
	if oldPending || next.position != 2*time.Second {
		t.Fatal("old worker result crossed a seek")
	}
	_ = s.Close()
	select {
	case <-s.done:
		t.Fatal("worker exited during its held native operation")
	default:
	}
	next.picture <- true
	select {
	case <-s.done:
	case <-time.After(3 * time.Second):
		t.Fatal("worker did not drain on close")
	}
	if _, _, ok := s.Frame(time.Now()); ok {
		t.Fatal("late result became visible after close")
	}
}

func TestFrameServerOwnedViewDrawsAndAcceptsInputDuringHold(t *testing.T) {
	e := &testFrameBackend{requests: make(chan testFrameRequest, 1), unblock: make(chan struct{}), width: 60}
	s := startFrameServer(func(<-chan struct{}) (frameServerBackend, error) { return ownedPictureTestBackend{e}, nil }, true)
	t.Cleanup(func() {
		_ = s.Close()
		close(e.unblock)
		select {
		case <-s.done:
		case <-time.After(3 * time.Second):
			t.Error("owner did not drain")
		}
	})
	player := ui.NewEngineVideoPlayer(s)
	var input, sawEstimate bool
	var estimatedDraws int
	now := time.Unix(1, 0)
	window := ui.NewTester(func(c *ui.Context) {
		input = input || c.Shortcut(0, ui.KeyF9)
		ui.Video(c, player).Fill().DrawOver(func(_ *ui.Painter, _ ui.Rect) {
			s.mu.Lock()
			_, ok := s.preview.estimate(now)
			s.mu.Unlock()
			if ok {
				sawEstimate = true
				estimatedDraws++
			}
		})
	}, 48, 48)
	first := readFrameRequest(t, e)
	first.picture <- true
	waitFrameServer(t, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.pending.picture.RGBA != nil
	})
	window.Frame()
	hold := readFrameRequest(t, e)
	// Give the UI a pair of fixture clock observations with an exact
	// virtual time. The blocked owner cannot publish any further samples.
	s.mu.Lock()
	preview := s.preview
	sample := frameServerSample{taken: now.Add(-16 * time.Millisecond), confirmedAt: time.Second,
		duration: time.Minute, confirmed: true, playing: true, state: media.Ready}
	preview.sample(preview.revision, sample)
	sample.taken, sample.confirmedAt = now, sample.confirmedAt+16*time.Millisecond
	preview.sample(preview.revision, sample)
	s.mu.Unlock()

	for step := 1; step <= 12; step++ {
		now = sample.taken.Add(time.Second * time.Duration(step) / 60)
		window.Frame()
		if step == 6 {
			window.SetSize(96, 64)
			window.Key(0, ui.KeyF9)
		}
		img := window.Image()
		if img.RGBAAt(img.Bounds().Dx()/2, img.Bounds().Dy()/2) != (color.RGBA{R: 60, G: 10, B: 20, A: 255}) {
			t.Fatal("a held frame disappeared or was overwritten during a draw")
		}
	}
	if !input || !sawEstimate || estimatedDraws < 12 || window.Image().Bounds().Dx() != 96 {
		t.Fatal("input, resize or estimated overlay time did not reach the UI")
	}
	player.Close()
	hold.picture <- true
	select {
	case <-s.done:
	case <-time.After(3 * time.Second):
		t.Fatal("owner did not exit after releasing the mock hold")
	}
}
