//go:build mygo_frameserver

package video

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/internal/media"
	"github.com/egoist/mygo/internal/scene"
)

type testFrameRequest struct {
	position  time.Duration
	width     int
	protected *scene.Surface
	picture   chan bool
}

type testFrameBackend struct {
	frameServerBackend
	unblock           chan struct{}
	requests          chan testFrameRequest
	position          time.Duration
	width             int
	preparing, paused bool
	protected         *scene.Surface
	readbacks         atomic.Int32
	lastReadback      atomic.Pointer[scene.Surface]
}

func (e *testFrameBackend) Frame(time.Time) (media.Picture, bool, bool) {
	request := testFrameRequest{position: e.position, width: e.width, protected: e.protected, picture: make(chan bool, 1)}
	select {
	case e.requests <- request:
	case <-e.unblock:
		return media.Picture{}, false, false
	}
	select {
	case ok := <-request.picture:
		if !ok {
			return media.Picture{}, false, false
		}
	case <-e.unblock:
		return media.Picture{}, false, false
	}
	surface := &scene.Surface{NativeID: uint64(request.position)}
	return media.Picture{Surface: surface, W: request.width, H: 180, RGBA: func([]byte) []byte {
		e.lastReadback.Store(surface)
		e.readbacks.Add(1)
		return []byte{byte(request.width), 10, 20, 255}
	}}, true, true
}

func (*testFrameBackend) SetWake(func())                               {}
func (*testFrameBackend) State() (media.State, error)                  { return media.Ready, nil }
func (*testFrameBackend) Duration() time.Duration                      { return 10 * time.Minute }
func (*testFrameBackend) PausedSeekFrameDelay(time.Time) time.Duration { return 0 }
func (*testFrameBackend) Close() error                                 { return nil }
func (e *testFrameBackend) Position() time.Duration                    { return e.position }
func (e *testFrameBackend) ConfirmedPosition() (time.Duration, bool)   { return e.position, !e.preparing }
func (e *testFrameBackend) PrepareStart(at time.Duration)              { e.position, e.preparing = at, true }
func (e *testFrameBackend) PresentStart()                              { e.preparing = false }
func (e *testFrameBackend) Seek(at time.Duration)                      { e.position = at }
func (e *testFrameBackend) SeekPaused(at time.Duration)                { e.Seek(at) }
func (e *testFrameBackend) Play()                                      { e.paused = false }
func (e *testFrameBackend) Pause()                                     { e.paused = true }
func (e *testFrameBackend) protectSurface(surface *scene.Surface)      { e.protected = surface }

func readFrameRequest(t *testing.T, e *testFrameBackend) testFrameRequest {
	t.Helper()
	select {
	case req := <-e.requests:
		return req
	case <-time.After(3 * time.Second):
		t.Fatal("worker did not request a frame")
		return testFrameRequest{}
	}
}

func newTestFrameServer(t *testing.T, width int) (*frameServer, *testFrameBackend) {
	t.Helper()
	e := &testFrameBackend{requests: make(chan testFrameRequest, 1), unblock: make(chan struct{}), width: width}
	s := newFrameServer(func(<-chan struct{}) (frameServerBackend, error) { return e, nil })
	t.Cleanup(func() {
		_ = s.Close()
		close(e.unblock)
		select {
		case <-s.done:
		case <-time.After(3 * time.Second):
			t.Error("worker did not shut down")
		}
	})
	return s, e
}

func waitFrameServer(t *testing.T, predicate func() bool) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for !predicate() {
		select {
		case <-ticker.C:
		case <-deadline:
			t.Fatal("worker did not publish expected state")
		}
	}
}

func pendingSurface(s *frameServer) *scene.Surface {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pending.picture.Surface
}

func TestFrameServerSlowTransferDoesNotStopUI(t *testing.T) {
	const delay = 150 * time.Millisecond
	s, e := newTestFrameServer(t, 640)
	s.PrepareStart(3 * time.Second)
	s.Frame(time.Now())
	req := readFrameRequest(t, e)
	start := time.Now()
	transferred := make(chan struct{})
	timer := time.AfterFunc(delay, func() { req.picture <- true; close(transferred) })
	defer timer.Stop()
	ticks := 0
	deadline := time.After(3 * time.Second)
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
observing:
	for {
		select {
		case <-ticker.C:
			_, _, ok := s.Frame(time.Now())
			_, _ = s.State()
			_ = s.Position()
			ticks++
			if ok {
				break observing
			}
		case <-transferred:
			break observing
		case <-deadline:
			t.Fatal("UI did not finish")
		}
	}
	waitFrameServer(t, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.pending.picture.Surface != nil || s.shown.picture.Surface != nil
	})
	if ticks < 6 {
		t.Fatalf("only %d UI ticks during a %v transfer", ticks, delay)
	}
	t.Logf("%d UI ticks while the mock transfer took %v (injected %v)", ticks, time.Since(start).Round(time.Millisecond), delay)
}

func TestFrameServerFirstFrameAndSeekGeneration(t *testing.T) {
	s, e := newTestFrameServer(t, 640)
	s.PrepareStart(2 * time.Second)
	s.Frame(time.Now())
	first := readFrameRequest(t, e)
	if first.position != 2*time.Second {
		t.Fatalf("startup transfer position = %v", first.position)
	}
	first.picture <- true
	waitFrameServer(t, func() bool { return pendingSurface(s) != nil })
	shown, changed, ok := s.Frame(time.Now())
	if !changed || !ok || shown.W != 640 {
		t.Fatalf("startup: changed=%v ok=%v width=%d", changed, ok, shown.W)
	}
	s.PresentStart()
	inflight := readFrameRequest(t, e)
	if inflight.protected != shown.Surface {
		t.Fatalf("worker did not protect the displayed texture")
	}
	s.Seek(15 * time.Second)
	s.SeekPaused(42 * time.Second)
	if at := s.Position(); at != 42*time.Second {
		t.Fatalf("requested position = %v", at)
	}
	if _, confirmed := s.ConfirmedPosition(); confirmed {
		t.Fatal("old position remains confirmed during seek")
	}
	inflight.picture <- true
	next := readFrameRequest(t, e)
	if pendingSurface(s) != nil || next.position != 42*time.Second || next.protected != shown.Surface {
		t.Fatalf("stale transfer or wrong seek target: %+v", next)
	}
	next.picture <- true
	waitFrameServer(t, func() bool { return pendingSurface(s) != nil })
	result, changed, ok := s.Frame(time.Now())
	if !ok || !changed || result.Surface.NativeID != uint64(42*time.Second) {
		t.Fatalf("latest seek picture missing: ok=%v changed=%v surface=%+v", ok, changed, result.Surface)
	}
}

func TestFrameServerCloseAndReplacement(t *testing.T) {
	old, oldBackend := newTestFrameServer(t, 640)
	old.PrepareStart(time.Minute)
	old.Frame(time.Now())
	inflight := readFrameRequest(t, oldBackend)
	old.Close()
	old.Close()
	if _, _, ok := old.Frame(time.Now()); ok {
		t.Fatal("closed stream exposed a picture")
	}
	inflight.picture <- true
	waitFrameServer(t, func() bool {
		select {
		case <-old.done:
			return true
		default:
			return false
		}
	})
	if pendingSurface(old) != nil {
		t.Fatal("closed stream published its late frame")
	}
	for _, mode := range []string{"playing", "paused"} {
		t.Run(mode, func(t *testing.T) {
			paused := mode == "paused"
			replacement, nextBackend := newTestFrameServer(t, 320)
			replacement.PrepareStart(time.Minute)
			if paused {
				replacement.Pause()
			}
			replacement.Frame(time.Now())
			first := readFrameRequest(t, nextBackend)
			if first.position != time.Minute || first.width != 320 || nextBackend.paused != paused {
				t.Fatalf("replacement did not prepare at restored position: %+v", first)
			}
			first.picture <- true
			waitFrameServer(t, func() bool { return pendingSurface(replacement) != nil })
			picture, changed, ok := replacement.Frame(time.Now())
			if !changed || !ok || picture.W != 320 {
				t.Fatalf("replacement picture missing: changed=%v ok=%v size=%dx%d", changed, ok, picture.W, picture.H)
			}
		})
	}
}

func TestFrameServerReadbackAndOpenFailure(t *testing.T) {
	s, e := newTestFrameServer(t, 640)
	s.Frame(time.Now())
	req := readFrameRequest(t, e)
	req.picture <- true
	waitFrameServer(t, func() bool { return pendingSurface(s) != nil })
	pic, _, _ := s.Frame(time.Now())
	if pixels := pic.RGBA(nil); pixels != nil {
		t.Fatal("first CPU readback returned before the worker")
	}
	req = readFrameRequest(t, e)
	req.picture <- false
	waitFrameServer(t, func() bool { return pendingSurface(s) != nil })
	pic, changed, ok := s.Frame(time.Now())
	if pixels := pic.RGBA(nil); !changed || !ok || len(pixels) != 4 || pixels[1] != 10 {
		t.Fatalf("CPU readback: changed=%v ok=%v pixels=%v", changed, ok, pixels)
	}
	for range 2 {
		readFrameRequest(t, e).picture <- true
		waitFrameServer(t, func() bool { return pendingSurface(s) != nil })
		pic, changed, ok = s.Frame(time.Now())
		if !changed || !ok || len(pic.RGBA(nil)) != 4 {
			t.Fatal("CPU drawing stopped receiving pixels on later frames")
		}
	}

	want := errors.New("synthetic open failure")
	failed := newFrameServer(func(<-chan struct{}) (frameServerBackend, error) { return nil, want })
	defer failed.Close()
	waitFrameServer(t, func() bool {
		state, err := failed.State()
		return state == media.Failed && errors.Is(err, want)
	})
}

func TestFrameServerStartupProbeCopiesOnlyFirstPicture(t *testing.T) {
	s, e := newTestFrameServer(t, 1280)
	s.PrepareStart(0)
	s.Frame(time.Now())
	readFrameRequest(t, e).picture <- true
	waitFrameServer(t, func() bool { return pendingSurface(s) != nil })
	first, changed, ok := s.Frame(time.Now())
	if !changed || !ok || e.readbacks.Load() != 0 {
		t.Fatal("first shared frame was not available without a readback")
	}
	s.ProbeReadback()
	for range 3 {
		readFrameRequest(t, e).picture <- true
		waitFrameServer(t, func() bool { return pendingSurface(s) != nil })
		if _, changed, ok := s.Frame(time.Now()); !changed || !ok {
			t.Fatal("continued shared frame was not available")
		}
	}
	if got := e.readbacks.Load(); got != 1 || e.lastReadback.Load() != first.Surface {
		t.Fatalf("startup probe copied %d frames, last copy was first frame: %t", got, e.lastReadback.Load() == first.Surface)
	}
}

func TestFrameServerReadbackProbeDiscardedOnSeekAndClose(t *testing.T) {
	s, e := newTestFrameServer(t, 1280)
	s.Frame(time.Now())
	readFrameRequest(t, e).picture <- true
	waitFrameServer(t, func() bool { return pendingSurface(s) != nil })
	s.Frame(time.Now())
	old := readFrameRequest(t, e)
	s.ProbeReadback()
	s.SeekPaused(5 * time.Second)
	s.ProbeReadback() // The previously shown picture still belongs to the old seek.
	old.picture <- true
	next := readFrameRequest(t, e)
	if next.position != 5*time.Second || e.readbacks.Load() != 0 {
		t.Fatalf("readback survived seek: position=%v copies=%d", next.position, e.readbacks.Load())
	}
	next.picture <- true
	waitFrameServer(t, func() bool { return pendingSurface(s) != nil })
	if pic, changed, ok := s.Frame(time.Now()); !changed || !ok || pic.Surface.NativeID != uint64(5*time.Second) {
		t.Fatal("seek did not present its new shared texture")
	}
	closing := readFrameRequest(t, e)
	s.ProbeReadback()
	s.Close()
	s.ProbeReadback()
	closing.picture <- true
	select {
	case <-s.done:
	case <-time.After(3 * time.Second):
		t.Fatal("worker did not stop")
	}
	if e.readbacks.Load() != 0 || s.readbackProbe != nil {
		t.Fatalf("readback survived close: copies=%d queued=%t", e.readbacks.Load(), s.readbackProbe != nil)
	}
}
