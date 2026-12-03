//go:build mygo_frameserver

package video

import (
	"runtime"
	"sync"
	"time"

	"github.com/egoist/mygo/internal/media"
	"github.com/egoist/mygo/internal/scene"
)

type frameServerBackend interface {
	media.Engine
	media.StartPreparer
	media.PausedSeeker
	ConfirmedPosition() (time.Duration, bool)
	protectSurface(*scene.Surface)
}

type frameServerPicture struct {
	picture    media.Picture
	generation uint64
	pixels     []byte
}

type frameServerSample struct {
	state                           media.State
	err                             error
	duration, position, confirmedAt time.Duration
	confirmed                       bool
	pollAt, taken                   time.Time
	playing                         bool
}

// frameServer keeps Media Foundation calls off the UI thread. The worker
// owns the backend. The mutex protects commands and completed samples only.
type frameServer struct {
	mu                         sync.Mutex
	signal                     chan struct{}
	stop, done                 chan struct{}
	wake                       func()
	commands                   []func(frameServerBackend)
	generation                 uint64
	started, requested, closed bool
	sample                     frameServerSample
	pending, shown             frameServerPicture
	output                     media.Picture
	readback                   bool
	preview                    *frameServerPreview
}

func newFrameServer(open func(<-chan struct{}) (frameServerBackend, error)) *frameServer {
	return startFrameServer(open, false)
}

func startFrameServer(open func(<-chan struct{}) (frameServerBackend, error), fixture bool) *frameServer {
	s := &frameServer{
		signal: make(chan struct{}, 1),
		stop:   make(chan struct{}),
		done:   make(chan struct{}),
	}
	if fixture {
		s.preview = &frameServerPreview{}
	}
	go s.run(open)
	return s
}

func (s *frameServer) signalWorker() {
	select {
	case s.signal <- struct{}{}:
	default:
	}
}

func (s *frameServer) backendWake() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	if s.preview != nil {
		s.preview.invalidate()
	}
	s.requested = true
	s.signalWorker()
	s.mu.Unlock()
}

func (s *frameServer) run(open func(<-chan struct{}) (frameServerBackend, error)) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(s.done)
	select {
	case <-s.stop:
		return
	default:
	}
	e, err := open(s.stop)
	if err != nil {
		s.mu.Lock()
		if !s.closed {
			s.sample.state, s.sample.err = media.Failed, err
		}
		wake := s.wake
		s.mu.Unlock()
		if wake != nil {
			wake()
		}
		return
	}
	defer func() {
		e.SetWake(nil)
		err := e.Close()
		if s.preview != nil {
			s.mu.Lock()
			s.preview.closeErr = err
			s.mu.Unlock()
		}
	}()
	e.SetWake(s.backendWake)
	for range s.signal {
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return
		}
		commands := s.commands
		s.commands = nil
		started, requested, generation := s.started, s.requested, s.generation
		shown, readback := s.shown, s.readback
		var revision uint64
		if s.preview != nil {
			revision = s.preview.revision
		}
		s.requested = false
		s.mu.Unlock()

		for _, command := range commands {
			select {
			case <-s.stop:
				return
			default:
				command(e)
			}
		}
		now := time.Now()
		e.protectSurface(shown.picture.Surface)
		var picture media.Picture
		if started && requested {
			if pic, changed, ok := e.Frame(now); changed && ok {
				picture = pic
			}
		}
		var pixels []byte
		if s.preview != nil {
			select {
			case <-s.stop:
				return
			default:
			}
			picture = immutableFixturePicture(picture)
		} else if readback {
			// The last delivered texture stays protected during this cycle.
			switch {
			case picture.RGBA != nil:
				pixels = picture.RGBA(nil)
			case shown.generation == generation && shown.pixels == nil && shown.picture.RGBA != nil:
				pixels = shown.picture.RGBA(nil)
			}
		}
		var sample frameServerSample
		sample.state, sample.err = e.State()
		sample.duration, sample.position = e.Duration(), e.Position()
		var taken time.Time
		if s.preview != nil {
			taken = time.Now()
		}
		sample.confirmedAt, sample.confirmed = e.ConfirmedPosition()
		if s.preview != nil {
			if backend, ok := e.(interface{ fixturePlaying() bool }); ok {
				sample.playing = backend.fixturePlaying()
			}
			if time.Since(taken) <= 10*time.Millisecond {
				sample.taken = taken
			}
		}
		if delay := e.PausedSeekFrameDelay(now); delay > 0 {
			sample.pollAt = now.Add(delay)
		}
		s.publish(generation, sample, picture, shown.picture.Surface, pixels, revision)
	}
}

func (s *frameServer) publish(generation uint64, next frameServerSample, picture media.Picture, readSurface *scene.Surface, pixels []byte, revision uint64) {
	s.mu.Lock()
	if s.closed || s.generation != generation {
		s.mu.Unlock()
		return
	}
	// Never compare error interfaces: a backend can return a non-comparable error.
	changed := next.state != s.sample.state || next.duration != s.sample.duration ||
		next.confirmed != s.sample.confirmed || next.pollAt != s.sample.pollAt
	s.sample = next
	if s.preview != nil {
		s.preview.sample(revision, next)
	}
	if s.hasPicture(picture) {
		s.pending = frameServerPicture{picture: picture, generation: generation, pixels: pixels}
		changed = true
	} else if pixels != nil && s.pending.picture.Surface == nil && s.shown.picture.Surface == readSurface {
		s.pending = s.shown
		s.pending.pixels = pixels
		changed = true
	}
	wake := s.wake
	s.mu.Unlock()
	if changed && wake != nil {
		wake()
	}
}

// A CPU renderer or capture can request a copy without waiting for a
// transfer. Subsequent pictures carry pixels copied by the worker. The
// first read may return no pixels until the worker wakes the window.
func (s *frameServer) pictureRGBA(pixels []byte) func([]byte) []byte {
	if pixels != nil {
		return func(dst []byte) []byte { return append(dst[:0], pixels...) }
	}
	return func([]byte) []byte {
		s.mu.Lock()
		defer s.mu.Unlock()
		if !s.closed && !s.readback {
			s.readback = true
			s.signalWorker()
		}
		return nil
	}
}

func (s *frameServer) command(command func(frameServerBackend), reset bool, target time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	if s.preview != nil {
		s.preview.invalidate()
	}
	if reset {
		s.generation++
		s.pending = frameServerPicture{}
		s.sample.position, s.sample.confirmed, s.sample.pollAt = target, false, time.Time{}
	}
	s.commands = append(s.commands, command)
	s.requested = true
	s.signalWorker()
}

func (s *frameServer) SetWake(wake func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.wake = wake
	}
}

func (s *frameServer) hasPicture(picture media.Picture) bool {
	if s.preview != nil {
		return picture.RGBA != nil
	}
	return picture.Surface != nil
}

func (s *frameServer) Frame(time.Time) (media.Picture, bool, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return media.Picture{}, false, false
	}
	s.started, s.requested = true, true
	s.signalWorker()
	changed := s.hasPicture(s.pending.picture)
	if changed {
		s.shown, s.pending = s.pending, frameServerPicture{}
		s.output = s.shown.picture
		if s.preview != nil {
			s.preview.delivered++
		} else {
			s.output.RGBA = s.pictureRGBA(s.shown.pixels)
		}
	}
	return s.output, changed, s.hasPicture(s.output)
}

func (*frameServer) Interval() time.Duration { return time.Second / 60 }

func (s *frameServer) State() (media.State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sample.state, s.sample.err
}

func (s *frameServer) Size() (int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.shown.picture.W, s.shown.picture.H
}

func (s *frameServer) Duration() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sample.duration
}

func (s *frameServer) Position() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sample.position
}

func (s *frameServer) ConfirmedPosition() (time.Duration, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sample.confirmedAt, s.sample.confirmed && !s.closed
}

func (s *frameServer) PrepareStart(at time.Duration) {
	s.command(func(e frameServerBackend) { e.PrepareStart(at) }, true, at)
}

func (s *frameServer) PresentStart() {
	s.command(func(e frameServerBackend) { e.PresentStart() }, false, 0)
}

func (s *frameServer) Play() {
	s.command(func(e frameServerBackend) { e.Play() }, false, 0)
}

func (s *frameServer) Pause() {
	s.command(func(e frameServerBackend) { e.Pause() }, false, 0)
}

func (s *frameServer) Seek(at time.Duration) {
	s.command(func(e frameServerBackend) { e.Seek(at) }, true, at)
}

func (s *frameServer) SeekPaused(at time.Duration) {
	s.command(func(e frameServerBackend) { e.SeekPaused(at) }, true, at)
}

func (s *frameServer) PausedSeekFrameDelay(now time.Time) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sample.pollAt.IsZero() {
		return 0
	}
	// If the deadline is due, ensure another view even while the worker
	// is processing the request just made by Frame.
	return max(s.Interval(), s.sample.pollAt.Sub(now))
}

func (s *frameServer) SetLoop(loop bool) {
	s.command(func(e frameServerBackend) { e.SetLoop(loop) }, false, 0)
}

func (s *frameServer) SetRate(rate float64) {
	s.command(func(e frameServerBackend) { e.SetRate(rate) }, false, 0)
}

func (s *frameServer) SetVolume(volume float64) {
	s.command(func(e frameServerBackend) { e.SetVolume(volume) }, false, 0)
}

func (s *frameServer) SetMuted(muted bool) {
	s.command(func(e frameServerBackend) { e.SetMuted(muted) }, false, 0)
}

func (s *frameServer) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		s.commands, s.wake = nil, nil
		s.pending, s.shown = frameServerPicture{}, frameServerPicture{}
		s.output = media.Picture{}
		s.sample = frameServerSample{state: media.Ended}
		close(s.stop)
		s.signalWorker()
	}
	return nil
}
