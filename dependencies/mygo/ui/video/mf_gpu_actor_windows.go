//go:build amd64 && mygo_mfgpudiag && !mygo_measure58 && !mygo_measure60

package video

import (
	"errors"
	"math"
	"net/url"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/internal/media"
	"github.com/egoist/mygo/ui"
)

type gpuSample struct {
	state                           media.State
	err                             error
	duration, position, confirmedAt time.Duration
	confirmed                       bool
	pollAt                          time.Time
}

type gpuFrameServer struct {
	mu                                    sync.Mutex
	owner                                 *gpuOwner
	signal                                chan struct{}
	stop, done                            chan struct{}
	commands                              []func(*mfEngine)
	wake                                  func()
	started, requested, closed, delivered bool
	sample                                gpuSample
	picture                               media.Picture
	closeErr                              error
}

type MFGPUFixture struct {
	Player *ui.VideoPlayer
	server *gpuFrameServer
}

// OpenMFGPUFixture participates only in the generated-media test entry.
func OpenMFGPUFixture(path string, previous *MFGPUFixture, hold func(<-chan struct{})) (*MFGPUFixture, error) {
	if !filepath.IsAbs(path) || len(filepath.VolumeName(path)) != 2 || !strings.EqualFold(filepath.Ext(path), ".mp4") {
		return nil, errors.New("GPU fixture needs a generated local MP4")
	}
	return openMFGPU(source{url: fileURL(path), path: path}, previous, hold), nil
}

// OpenMFGPURelay accepts only the app's existing IPv4 loopback HLS relay.
// Authorization and upstream requests remain the responsibility of that relay.
func OpenMFGPURelay(local string) (*MFGPUFixture, error) {
	if !isMFGPURelay(local) {
		return nil, errors.New("GPU playback requires a local HLS relay")
	}
	return openMFGPU(source{url: local}, nil, nil), nil
}

func isMFGPURelay(local string) bool {
	u, err := url.Parse(local)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.User != nil ||
		u.Opaque != "" || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" || u.RawPath != "" ||
		len(u.Path) > 16000 || !strings.HasSuffix(u.Path, ".m3u8") {
		return false
	}
	port, err := strconv.ParseUint(u.Port(), 10, 16)
	token, file, ok := strings.Cut(strings.TrimPrefix(u.Path, "/"), "/")
	return err == nil && port != 0 && ok && len(token) == 43 && mfGPURelayComponent(token) && mfGPURelayComponent(strings.TrimSuffix(file, ".m3u8"))
}

func mfGPURelayComponent(s string) bool {
	return s != "" && strings.IndexFunc(s, func(c rune) bool {
		return !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_')
	}) == -1
}

func openMFGPU(src source, previous *MFGPUFixture, hold func(<-chan struct{})) *MFGPUFixture {
	s := &gpuFrameServer{signal: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{})}
	s.owner = &gpuOwner{stop: s.stop, hold: hold}
	go s.run(src, previous)
	return &MFGPUFixture{Player: ui.NewEngineVideoPlayer(s), server: s}
}

func (f *MFGPUFixture) Done() <-chan struct{} { return f.server.done }
func (f *MFGPUFixture) CloseResult() error {
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	return f.server.closeErr
}
func (f *MFGPUFixture) Visible() uint64 { return f.server.owner.input.Visible().Serial }

func (s *gpuFrameServer) run(src source, previous *MFGPUFixture) {
	defer close(s.done)
	if previous != nil {
		select {
		case <-s.stop:
			return
		case <-previous.Done():
			if previous.CloseResult() != nil {
				s.publish(gpuSample{state: media.Failed, err: errGPUFixture}, media.Picture{}, 0)
				return
			}
		}
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	select {
	case <-s.stop:
		return
	default:
	}
	hr, _, _ := procCoInitializeEx.Call(0, 0) // MTA owns MF and all producer operations.
	if failed(hr) {
		s.publish(gpuSample{state: media.Failed, err: errGPUFixture}, media.Picture{}, 0)
		return
	}
	defer ole32.NewProc("CoUninitialize").Call()
	if err := loadMediaFoundation(); err != nil {
		s.publish(gpuSample{state: media.Failed, err: errGPUFixture}, media.Picture{}, 0)
		return
	}
	e, err := openMFEngine(src, s.owner)
	if err != nil {
		s.publish(gpuSample{state: media.Failed, err: errGPUFixture}, media.Picture{}, 0)
		return
	}
	defer func() {
		e.SetWake(nil)
		err := e.Close()
		s.owner.close()
		s.mu.Lock()
		s.closeErr = err
		s.mu.Unlock()
	}()
	e.SetWake(func() {
		s.mu.Lock()
		if !s.closed {
			s.requested = true
			s.signalWorker()
		}
		s.mu.Unlock()
	})
	for range s.signal {
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return
		}
		commands := s.commands
		s.commands = nil
		requested := s.started && s.requested
		s.requested = false
		generation := s.owner.input.Generation()
		s.mu.Unlock()
		if s.owner.input.Failed() {
			s.publish(gpuSample{state: media.Failed, err: errGPUFixture}, media.Picture{}, generation)
			return
		}
		for _, command := range commands {
			select {
			case <-s.stop:
				return
			default:
				command(e)
			}
		}
		now := time.Now()
		var pic media.Picture
		var changed bool
		if requested {
			pic, changed, _ = e.Frame(now)
		}
		var sample gpuSample
		sample.state, sample.err = e.State()
		sample.duration, sample.position = e.Duration(), e.Position()
		sample.confirmedAt, sample.confirmed = e.ConfirmedPosition()
		if delay := e.PausedSeekFrameDelay(now); delay > 0 {
			sample.pollAt = now.Add(delay)
		}
		if owner := s.owner; changed && owner.seeking {
			// Only the first post-seek publication needs the synthetic landing check.
			const tolerance = 250 * time.Millisecond
			clockDelta := sample.confirmedAt - owner.seekAt
			changed = false
			if sample.confirmed && owner.pts >= 0 && owner.pts <= math.MaxInt64/100 {
				frameDelta := time.Duration(owner.pts)*100 - owner.seekAt
				changed = frameDelta >= -tolerance && frameDelta <= tolerance && clockDelta >= -tolerance && clockDelta <= tolerance
			}
			if changed {
				owner.seeking = false
			}
		}
		var marker media.Picture
		deliveryErr := errGPUFixture
		if changed && !s.owner.input.Failed() {
			select {
			case <-s.stop:
				return
			default:
			}
			copied, err := s.owner.copy(pic, generation)
			if err != nil {
				deliveryErr = err
				s.owner.fail()
			} else if copied {
				marker = s.owner.picture
			}
		}
		if s.owner.input.Failed() {
			s.publish(gpuSample{state: media.Failed, err: deliveryErr}, media.Picture{}, generation)
			return
		}
		s.publish(sample, marker, generation)
	}
}

func (s *gpuFrameServer) publish(next gpuSample, marker media.Picture, generation uint64) {
	s.mu.Lock()
	if s.closed || next.state != media.Failed && s.owner.input.Generation() != generation {
		s.mu.Unlock()
		return
	}
	changed := s.sample.state != next.state || s.sample.confirmed != next.confirmed || s.sample.duration != next.duration || marker.Surface != nil
	s.sample = next
	if marker.Surface != nil {
		s.picture = marker
	}
	wake := s.wake
	s.mu.Unlock()
	if changed && wake != nil {
		wake()
	}
}

func (s *gpuFrameServer) SetWake(wake func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.wake = wake
	}
}

func (s *gpuFrameServer) Frame(time.Time) (media.Picture, bool, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.sample.state == media.Failed {
		return media.Picture{}, false, false
	}
	s.started, s.requested = true, true
	s.signalWorker()
	present := s.picture.Surface != nil
	changed := present && !s.delivered
	s.delivered = s.delivered || present
	return s.picture, changed, present
}

func (s *gpuFrameServer) command(f func(*mfEngine), reset bool, target time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	if reset {
		s.owner.input.Seek()
		s.sample.position, s.sample.confirmed, s.sample.pollAt = target, false, time.Time{}
	}
	if len(s.commands) == 64 {
		s.owner.fail()
	} else {
		s.commands = append(s.commands, f)
	}
	s.requested = true
	s.signalWorker()
}

func (s *gpuFrameServer) signalWorker() {
	select {
	case s.signal <- struct{}{}:
	default:
	}
}

func (*gpuFrameServer) Interval() time.Duration { return time.Second / 60 }

func (s *gpuFrameServer) State() (media.State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sample.state, s.sample.err
}

func (s *gpuFrameServer) Size() (int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.picture.W, s.picture.H
}

func (s *gpuFrameServer) Duration() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sample.duration
}

func (s *gpuFrameServer) Position() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sample.position
}

func (s *gpuFrameServer) ConfirmedPosition() (time.Duration, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sample.confirmedAt, s.sample.confirmed && !s.closed
}

func (s *gpuFrameServer) PrepareStart(at time.Duration) {
	s.command(func(e *mfEngine) { e.PrepareStart(at) }, true, at)
}

func (s *gpuFrameServer) PresentStart() {
	s.command(func(e *mfEngine) { e.PresentStart() }, false, 0)
}

func (s *gpuFrameServer) Play() {
	s.command(func(e *mfEngine) { e.Play() }, false, 0)
}

func (s *gpuFrameServer) Pause() {
	s.command(func(e *mfEngine) { e.Pause() }, false, 0)
}

func (s *gpuFrameServer) Seek(at time.Duration) {
	s.command(func(e *mfEngine) { s.owner.seeking, s.owner.seekAt = true, at; e.Seek(at) }, true, at)
}

func (s *gpuFrameServer) SeekPaused(at time.Duration) {
	s.command(func(e *mfEngine) { s.owner.seeking, s.owner.seekAt = true, at; e.SeekPaused(at) }, true, at)
}

func (s *gpuFrameServer) PausedSeekFrameDelay(now time.Time) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sample.pollAt.IsZero() {
		if s.owner.input.HasWork() {
			return s.Interval()
		}
		return 0
	}
	// If the deadline is due, ensure another view even while the worker
	// is processing the request just made by Frame.
	return max(s.Interval(), s.sample.pollAt.Sub(now))
}

func (s *gpuFrameServer) SetLoop(loop bool) {
	s.command(func(e *mfEngine) { e.SetLoop(loop) }, false, 0)
}

func (s *gpuFrameServer) SetRate(rate float64) {
	s.command(func(e *mfEngine) { e.SetRate(rate) }, false, 0)
}

func (s *gpuFrameServer) SetVolume(volume float64) {
	s.command(func(e *mfEngine) { e.SetVolume(volume) }, false, 0)
}

func (s *gpuFrameServer) SetMuted(muted bool) {
	s.command(func(e *mfEngine) { e.SetMuted(muted) }, false, 0)
}

func (s *gpuFrameServer) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		s.commands, s.wake = nil, nil
		s.picture = media.Picture{}
		s.owner.input.Close()
		s.sample = gpuSample{state: media.Ended}
		close(s.stop)
		s.signalWorker()
	}
	return nil
}
