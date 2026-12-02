//go:build mygo_frameserver

package video

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/internal/media"
	"github.com/egoist/mygo/internal/scene"
	"github.com/egoist/mygo/ui"
)

func TestFrameServerStartRecoversAfterRestoreHasNoSeekedEvent(t *testing.T) {
	// The first tick was consumed during preroll, when the clock had
	// already moved. Restoring the requested position produces no event
	// and no new tick until the paused frame step can run.
	for _, target := range []time.Duration{0, 2 * time.Second} {
		t.Run(target.String(), func(t *testing.T) {
			clock := target.Seconds()
			pts := int64(target / (100 * time.Nanosecond))
			start := mfStart{target: target, phase: startSeeking, prerolled: true}
			transfers := 0
			transfer := func() bool { transfers++; return true }
			if start.acceptPicture(clock+0.05, pts, transfer) != mfStartClockAfter || transfers != 0 {
				t.Fatal("accepted a picture while the preroll clock was displaced")
			}
			if start.settleSeek(true, false, mfStartClockMatches(target, clock)) ||
				start.settleSeek(false, false, mfStartClockMatches(target, clock+0.05)) ||
				start.settleSeek(false, false, mfStartClockMatches(target, math.NaN())) ||
				start.phase != startSeeking {
				t.Fatal("advanced before the engine stopped seeking at the requested clock")
			}
			if !start.settleSeek(false, false, mfStartClockMatches(target, clock)) || start.phase != startPaused {
				t.Fatal("an unreported completed restore blocked the paused frame step")
			}
			if start.acceptPicture(clock, pts+2_000_000, transfer) != mfStartPTSAfter || transfers != 0 {
				t.Fatal("transferred a stale picture")
			}
			if start.acceptPicture(clock, pts, transfer) != 0 || start.phase != startReady || transfers != 1 {
				t.Fatal("the new paused target picture did not complete startup")
			}
		})
	}
}

func TestFrameServerStartRejectionClassifiesOverlappingFailures(t *testing.T) {
	cases := []struct {
		name  string
		clock float64
		pts   int64
		want  mfStartRejection
	}{
		{"nonfinite and late PTS", math.NaN(), 24_000_000, mfStartClockNonfinite | mfStartPTSAfter},
		{"infinite clock", math.Inf(1), 20_000_000, mfStartClockNonfinite},
		{"clock before target", 1.9, 20_000_000, mfStartClockBefore},
		{"clock after target and early PTS", 2.04, 16_000_000, mfStartClockAfter | mfStartPTSBefore},
		{"negative and early PTS", 2, -1, mfStartPTSNegative | mfStartPTSBefore},
		{"late PTS only", 2, 24_000_000, mfStartPTSAfter},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := mfStart{target: 2 * time.Second, phase: startPaused}
			if got := s.acceptPicture(c.clock, c.pts, func() bool {
				t.Fatal("rejected tick reached the transfer")
				return false
			}); got != c.want || s.phase != startPaused {
				t.Fatalf("rejection flags = %d, want %d; phase = %d", got, c.want, s.phase)
			}
		})
	}
	s := mfStart{target: 2 * time.Second, phase: startPaused}
	if got := s.acceptPicture(2, 20_000_000, func() bool { return false }); got != mfStartTransferFailed || s.phase != startPaused {
		t.Fatalf("transfer failure flags = %d, phase = %d", got, s.phase)
	}
}

func TestFrameServerStartRejectionKeepsOriginalTimeGate(t *testing.T) {
	for _, target := range []time.Duration{0, 2 * time.Second, 2 * time.Hour} {
		for _, delta := range []float64{-0.20, -0.016001, -0.016, 0, 0.016, 0.016001, 0.20, math.NaN(), math.Inf(-1), math.Inf(1)} {
			clock := target.Seconds() + delta
			for _, ptsDelta := range []int64{-20_000_000, -2_500_001, -2_500_000, -1, 0, 1_000_000, 1_000_001, 14_000_000} {
				pts := int64(target/(100*time.Nanosecond)) + ptsDelta
				// The published candidate's acceptance gate.
				offset := float64(pts)/10_000_000 - target.Seconds()
				want := math.Abs(clock-target.Seconds()) <= 0.016 && pts >= 0 && offset >= -0.25 && offset <= 0.10
				if got := mfStartPictureRejections(target, clock, pts) == 0; got != want {
					t.Errorf("target %v clock %g PTS %d acceptance = %v, want %v", target, clock, pts, got, want)
				}
			}
		}
	}
}

type startGateViewSample struct {
	clock  float64
	pts    int64
	result chan mfStartRejection
}

type startGateViewBackend struct {
	testFrameBackend
	start   mfStart
	samples chan startGateViewSample
}

func (e *startGateViewBackend) PrepareStart(at time.Duration) {
	e.testFrameBackend.PrepareStart(at)
	e.start = mfStart{target: at, phase: startPaused}
}

func (e *startGateViewBackend) Frame(time.Time) (media.Picture, bool, bool) {
	select {
	case sample := <-e.samples:
		rejected := e.start.acceptPicture(sample.clock, sample.pts, func() bool { return true })
		sample.result <- rejected
		if rejected == 0 {
			return media.Picture{
				Surface: &scene.Surface{Format: scene.SurfaceBGRA}, W: 1, H: 1,
				RGBA: func(dst []byte) []byte { return append(dst[:0], 32, 48, 64, 255) },
			}, true, true
		}
	default:
	}
	return media.Picture{}, false, false
}

func TestFrameServerStartGateInVideoView(t *testing.T) {
	e := &startGateViewBackend{samples: make(chan startGateViewSample, 1)}
	worker := newFrameServer(func(<-chan struct{}) (frameServerBackend, error) { return e, nil })
	player := ui.NewEngineVideoPlayer(worker)
	t.Cleanup(func() {
		player.Close()
		select {
		case <-worker.done:
		case <-time.After(3 * time.Second):
			t.Error("frame server did not close")
		}
	})
	if !player.PrepareStart(0) {
		t.Fatal("view player does not support a prepared start")
	}
	view := ui.NewTester(func(c *ui.Context) {
		// The native player reads its position and builds the Video on each view.
		_ = player.Position()
		_, _ = player.ConfirmedPosition()
		ui.Video(c, player).Fill()
	}, 200, 120)

	checkTick := func(clock float64, pts int64, want mfStartRejection) {
		result := make(chan mfStartRejection, 1)
		e.samples <- startGateViewSample{clock: clock, pts: pts, result: result}
		view.Frame()
		select {
		case got := <-result:
			if got != want {
				t.Fatalf("view tick rejection flags = %d, want %d", got, want)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("view did not request a tick")
		}
		if want != 0 && (player.Ready() || !player.Preparing()) {
			t.Fatal("the usual Video view completed startup on a rejected tick")
		}
	}
	checkTick(0.033, 0, mfStartClockAfter)
	checkTick(0, 14_000_000, mfStartPTSAfter)
	checkTick(0.033, 14_000_000, mfStartClockAfter|mfStartPTSAfter)
	checkTick(0, 0, 0)
	waitFrameServer(t, func() bool {
		view.Frame()
		w, h := player.Size()
		return player.Ready() && w == 1 && h == 1
	})
}
