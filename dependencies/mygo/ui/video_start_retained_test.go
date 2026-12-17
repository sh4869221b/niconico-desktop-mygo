package ui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/internal/media"
	"github.com/egoist/mygo/internal/scene"
)

type retainedStartEngine struct {
	media.Engine
	at              time.Duration
	presents, plays int
}

func (e *retainedStartEngine) PrepareStart(at time.Duration) { e.at = at }
func (e *retainedStartEngine) PresentStart()                 { e.presents++ }
func (e *retainedStartEngine) Play()                         { e.plays++ }
func (*retainedStartEngine) Pause()                          {}
func (*retainedStartEngine) SetWake(func())                  {}
func (*retainedStartEngine) Position() time.Duration         { return 0 }
func (*retainedStartEngine) Duration() time.Duration         { return time.Minute }
func (*retainedStartEngine) State() (media.State, error)     { return media.Ready, nil }
func (*retainedStartEngine) Interval() time.Duration         { return 0 }
func (*retainedStartEngine) Frame(time.Time) (media.Picture, bool, bool) {
	return media.Picture{W: 1, H: 1, RGBA: func(dst []byte) []byte { return append(dst[:0], 255, 0, 0, 255) }}, true, true
}

func TestRetainedStartWaitsForPreparedPicturePresentation(t *testing.T) {
	for _, paused := range []bool{false, true} {
		backend := &retainedStartEngine{}
		player := NewEngineVideoPlayer(backend)
		if !player.PrepareStart(7*time.Second) || backend.at != 7*time.Second {
			t.Fatal("engine did not prepare requested position")
		}
		player.seen = true
		player.holdEngine()
		if paused {
			player.Pause()
		}
		player.tickEngine()
		player.publish()
		if !player.Preparing() || backend.plays != 0 || !player.Ready() {
			t.Fatal("decoder readiness released audio before presentation")
		}
		player.presentSoftwareStart(&scene.Scene{})
		if backend.presents != 0 {
			t.Fatal("a frame with no video released audio")
		}
		player.presentSoftwareStart(&scene.Scene{Ops: []scene.Op{{Image: player.startImage, Rect: scene.Rect{W: 1, H: 1}}}})
		wantPlays := 1
		if paused {
			wantPlays = 0
		}
		if player.Preparing() || backend.presents != 1 || backend.plays != wantPlays {
			t.Fatalf("prepare=%t, presents=%d, plays=%d (want %d)", player.Preparing(), backend.presents, backend.plays, wantPlays)
		}
	}
}
