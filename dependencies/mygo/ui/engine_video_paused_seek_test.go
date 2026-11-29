package ui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/internal/media"
)

type silentSeekPicture struct {
	media.Engine
	polls, seeks, plays, transfers int
	ready                          bool
}

func (*silentSeekPicture) SetWake(func())              {}
func (*silentSeekPicture) Pause()                      {}
func (*silentSeekPicture) Close() error                { return nil }
func (*silentSeekPicture) Interval() time.Duration     { return time.Second / 30 }
func (*silentSeekPicture) State() (media.State, error) { return media.Ready, nil }
func (e *silentSeekPicture) Play()                     { e.plays++ }
func (e *silentSeekPicture) Seek(time.Duration)        { e.seeks++ }

func (e *silentSeekPicture) Frame(time.Time) (media.Picture, bool, bool) {
	e.polls++
	if !e.ready {
		return media.Picture{}, false, false
	}
	e.ready = false
	e.transfers++
	return media.Picture{W: 1, H: 1, RGBA: func(dst []byte) []byte { return append(dst[:0], 20, 40, 60, 255) }}, true, true
}

func TestPausedVideoPollsLatePictureOnKeyboardOrNeutralRedraw(t *testing.T) {
	for _, f9 := range []bool{false, true} {
		e := &silentSeekPicture{ready: true}
		stream := NewEngineVideoPlayer(e)
		stream.Pause()
		keySeen := false
		window := NewTester(func(c *Context) {
			keySeen = keySeen || c.Shortcut(0, KeyF9)
			Video(c, stream).Fill()
		}, 100, 100)
		if !stream.Ready() || e.transfers != 1 {
			t.Fatalf("initial picture not shown: %+v", e)
		}
		stream.Seek(566 * time.Second)
		window.Frame() // Seek's own redraw finds no new picture.
		polls := e.polls
		e.ready = true // Simulate an engine that does not emit a later wake.
		window.Advance(5 * time.Second)
		if e.polls != polls || e.transfers != 1 {
			t.Fatal("paused video polled without a wake")
		}
		if f9 {
			window.Key(0, KeyF9)
		} else {
			window.Frame()
		}
		if e.transfers != 2 || e.seeks != 1 || e.plays != 0 || !stream.Paused() || keySeen != f9 {
			t.Fatalf("failed to show the late frame with redraw (F9=%t): %+v", f9, e)
		}
		stream.Close()
	}
}

type scheduledSeekPicture struct {
	silentSeekPicture
	next bool
}

func (e *scheduledSeekPicture) SeekPaused(at time.Duration) {
	e.Seek(at)
	e.next = true
}

func (e *scheduledSeekPicture) PausedSeekFrameDelay(time.Time) time.Duration {
	if e.next {
		return time.Second
	}
	return 0
}

func (e *scheduledSeekPicture) Frame(now time.Time) (media.Picture, bool, bool) {
	picture, changed, ok := e.silentSeekPicture.Frame(now)
	if changed {
		e.next = false
	}
	return picture, changed, ok
}

func TestPausedVideoRequestsAcceptedSeekPictureWithoutInput(t *testing.T) {
	e := &scheduledSeekPicture{silentSeekPicture: silentSeekPicture{ready: true}}
	stream := NewEngineVideoPlayer(e)
	defer stream.Close()
	stream.Pause()
	window := NewTester(func(c *Context) { Video(c, stream).Fill() }, 100, 100)
	stream.Seek(566 * time.Second)
	window.Frame() // Seek's initial redraw did not have a new picture.
	e.ready = true // Backend becomes ready silently and has no land event.
	window.Advance(time.Second)
	if e.transfers != 2 || e.seeks != 1 || e.plays != 0 || !stream.Paused() {
		t.Fatalf("failed to present the current paused seek: %+v", e)
	}
	polls := e.polls
	window.Advance(30 * time.Second)
	if e.polls != polls {
		t.Fatal("continued building views after target transfer")
	}
}
