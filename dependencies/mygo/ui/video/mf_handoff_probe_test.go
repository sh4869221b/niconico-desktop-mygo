//go:build mygo_mf_handoff_probe

package video

import (
	"fmt"
	"image/color"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/internal/media"
	"github.com/egoist/mygo/ui"
)

func TestMFHandoffOwnsVisibleReadyAndInFlightSlots(t *testing.T) {
	var m mfHandoffProbe
	if _, ok := m.reserve(); ok {
		t.Fatal("worker armed before first presentation")
	}
	if !m.start(2*time.Second) || m.start(0) {
		t.Fatal("first presentation must activate once")
	}
	initial, changed := m.borrow()
	if changed || initial.pts != 2*time.Second {
		t.Fatal("activation changed the existing first image")
	}
	first, ok := m.reserve()
	if !ok || first.slot == initial.ticket.slot {
		t.Fatal("producer acquired the displayed slot")
	}
	if _, ok := m.reserve(); ok {
		t.Fatal("more than one write admitted")
	}
	if !m.complete(first, 2100*time.Millisecond, true, true) {
		t.Fatal("write did not become ready")
	}
	newest, ok := m.reserve()
	if !ok || newest.slot == first.slot || newest.slot == initial.ticket.slot {
		t.Fatal("producer acquired the ready or displayed slot")
	}
	if !m.complete(newest, 2200*time.Millisecond, true, true) {
		t.Fatal("latest complete picture was rejected")
	}
	shown, changed := m.borrow()
	if !changed || shown.ticket != newest || shown.pts != 2200*time.Millisecond {
		t.Fatal("presentation did not pick the latest complete picture")
	}
	last, ok := m.reserve()
	if !ok || last.slot == initial.ticket.slot || last.slot == shown.ticket.slot {
		t.Fatal("producer recycled a slot with a live render lease")
	}
	m.reset()
	if _, ok := m.reserve(); ok {
		t.Fatal("reset reclaimed an in-flight write")
	}
	if m.complete(last, 2200*time.Millisecond, true, true) {
		t.Fatal("pre-seek write made it through a reset")
	}
	if pic, _ := m.borrow(); pic.ticket.serial != 0 {
		t.Fatal("old image was presented in the new generation")
	}
	retry, ok := m.reserve()
	if !ok || retry.slot != last.slot {
		t.Fatal("reset lost track of the leases")
	}
	if m.complete(retry, 3*time.Second, true, false) {
		t.Fatal("a failed release published a picture")
	}
	if _, ok := m.reserve(); ok {
		t.Fatal("slot with uncertain keyed ownership was reused")
	}
	m.release(initial)
	m.release(shown)
	closing, ok := m.reserve()
	if !ok {
		t.Fatal("drained lease did not free a slot")
	}
	m.close()
	if m.complete(closing, 3*time.Second, true, true) {
		t.Fatal("post-close write became visible")
	}
	if _, ok := m.reserve(); ok {
		t.Fatal("closed producer accepted work")
	}
}

type handoffProbeEngine struct {
	media.Engine
	handoff         mfHandoffProbe
	clock           atomic.Int64 // an independent synthetic media clock
	first, block    bool
	independent     bool
	entered, resume chan struct{}
	complete        chan bool
	transfers       atomic.Int32
}

func (*handoffProbeEngine) SetWake(func())              {}
func (*handoffProbeEngine) Play()                       {}
func (*handoffProbeEngine) Pause()                      {}
func (*handoffProbeEngine) Close() error                { return nil }
func (*handoffProbeEngine) State() (media.State, error) { return media.Ready, nil }
func (*handoffProbeEngine) Interval() time.Duration     { return 0 }
func (*handoffProbeEngine) Size() (int, int)            { return 1, 1 }
func (e *handoffProbeEngine) Position() time.Duration   { return time.Duration(e.clock.Load()) }

func handoffProbePicture(ch byte) media.Picture {
	return media.Picture{W: 1, H: 1, RGBA: func(dst []byte) []byte {
		return append(dst[:0], ch, 0, 0, 255)
	}}
}

func (e *handoffProbeEngine) stalledWrite(ticket mfHandoffTicket) {
	e.transfers.Add(1)
	close(e.entered)
	<-e.resume
	e.complete <- e.handoff.complete(ticket, e.Position(), true, true)
}

func (e *handoffProbeEngine) Frame(time.Time) (media.Picture, bool, bool) {
	if !e.first {
		e.first = true
		return handoffProbePicture(60), true, true
	}
	if e.block {
		if ticket, ok := e.handoff.reserve(); ok {
			if e.independent {
				go e.stalledWrite(ticket)
			} else {
				e.stalledWrite(ticket)
			}
		}
	}
	frame, changed := e.handoff.borrow()
	defer e.handoff.release(frame)
	return handoffProbePicture(60 * byte(frame.ticket.serial)), changed, frame.ticket.serial > 0
}

// Both modes use the ordinary ui.Video widget and the very same stalled
// producer. A channel holds it for exactly twelve scheduled 60 Hz slots;
// no operating-system sleep or wall-time comparison decides the outcome.
func TestMFHandoffKeepsHeadlessViewAndOverlayDrawingDuringProducerStall(t *testing.T) {
	for _, separate := range []bool{false, true} {
		t.Run(fmt.Sprintf("separate=%t", separate), func(t *testing.T) {
			e := &handoffProbeEngine{independent: separate, entered: make(chan struct{}), resume: make(chan struct{}), complete: make(chan bool, 1)}
			player := ui.NewEngineVideoPlayer(e)
			defer player.Close()
			var overlays atomic.Int32
			var paintedClock atomic.Int64
			inputHandled := false
			window := ui.NewTester(func(c *ui.Context) {
				inputHandled = inputHandled || c.Shortcut(0, ui.KeyF9)
				position := player.Position()
				ui.Video(c, player).Fill().DrawOver(func(_ *ui.Painter, _ ui.Rect) {
					paintedClock.Store(int64(position))
					overlays.Add(1)
				})
			}, 48, 48)
			visible := func(want byte) {
				t.Helper()
				if got := window.Image().RGBAAt(24, 24); got != (color.RGBA{R: want, A: 255}) {
					t.Fatalf("unexpected visible picture: %v, want red %d", got, want)
				}
			}
			visible(60)
			if !e.handoff.start(0) {
				t.Fatal("existing first picture didn't arm the probe")
			}
			before := overlays.Load()
			e.block = true
			frameDone := make(chan struct{})
			go func() { window.Frame(); close(frameDone) }()
			resumed := false
			defer func() {
				if !resumed {
					close(e.resume)
				}
				<-frameDone
			}()
			<-e.entered
			if separate {
				<-frameDone
				visible(60)
			}
			for step := 1; step <= 12; step++ {
				e.clock.Store(int64(time.Second) * int64(step) / 60)
				if separate {
					window.Frame()
					visible(60)
				}
			}
			wantDraws := int32(0)
			if separate {
				wantDraws = 13 // request frame and twelve synthetic clock steps
				if paintedClock.Load() != int64(200*time.Millisecond) {
					t.Fatal("independent media clock never reached the overlay")
				}
			} else {
				select {
				case <-frameDone:
					t.Fatal("inline UI completed while its producer still owned the call")
				default:
				}
			}
			if got := overlays.Load() - before; got != wantDraws || e.transfers.Load() != 1 {
				t.Fatalf("during hold: overlay draws=%d want=%d, transfer attempts=%d", got, wantDraws, e.transfers.Load())
			}
			if separate {
				window.Key(0, ui.KeyF9)
				if !inputHandled {
					t.Fatal("input was not handled while the producer was held")
				}
			}
			t.Logf("during 200 ms virtual hold: %d completed overlay draws, %d producer attempt", wantDraws, e.transfers.Load())
			close(e.resume)
			resumed = true
			if !<-e.complete {
				t.Fatal("completed picture was rejected")
			}
			<-frameDone
			e.block = false
			window.Frame()
			visible(120)
		})
	}
}
