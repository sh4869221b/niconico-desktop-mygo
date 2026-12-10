//go:build (amd64 || arm64) && mygo_frameserver && !mygo_measure58

package video

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/internal/media"
)

// FrameServerEvent reports startup probes, GPU transfers and engine shutdown.
// The trace receiver can run on either playback thread or an MF callback thread.
type FrameServerEvent struct {
	EngineID                             uint64
	At                                   time.Time
	Elapsed, NativeElapsed, MutexElapsed time.Duration
	PTS                                  time.Duration
	Width, Height                        int
	OK, Closed                           bool
	// StartupStage identifies a startup probe. StartupValue is its numeric
	// result or Media Foundation state. These probes are not transfers.
	StartupStage string
	StartupValue uint32
	StartupCount uint32 // Number of observations represented by a startup event.
	GPU          *FrameServerGPUTrace
}

var frameServerTrace atomic.Pointer[func(FrameServerEvent)]
var errFrameServerClosed = errors.New("video: frame server closed before opening")

// A replacement can be queued immediately. Its engine opens once earlier
// closing workers release their audio and video resources.
var frameServersClosing = struct {
	sync.Mutex
	workers map[<-chan struct{}]struct{}
}{workers: make(map[<-chan struct{}]struct{})}

// SetFrameServerTrace sets a receiver for experiment measurements.
func SetFrameServerTrace(trace func(FrameServerEvent)) {
	if trace == nil {
		frameServerTrace.Store(nil)
		return
	}
	frameServerTrace.Store(&trace)
}

func newEngine(s source) (media.Engine, error) {
	mode := os.Getenv("MYGO_FRAME_SERVER")
	delay := time.Duration(0)
	gpuMode := os.Getenv("MYGO_FRAME_GPU")
	gpuProbe := os.Getenv("MYGO_FRAME_GPU_PROBE")
	if mode != "" && mode != "independent" && mode != "baseline" {
		return nil, fmt.Errorf("video: MYGO_FRAME_SERVER must be baseline or independent")
	}
	if mode == "" {
		if gpuMode != "" || gpuProbe != "" {
			return nil, errors.New("video: MYGO_FRAME_GPU needs an explicit Frame Server mode")
		}
		return newDefaultMFEngine(s, nil)
	}
	if gpuMode != "" && gpuMode != "observe" && gpuMode != "required" {
		return nil, errors.New("video: MYGO_FRAME_GPU must be observe or required")
	}
	if gpuProbe != "" && (gpuMode != "observe" || gpuProbe != "first-readback") {
		return nil, errors.New("video: MYGO_FRAME_GPU_PROBE=first-readback requires MYGO_FRAME_GPU=observe")
	}
	if gpuProbe != "" && frameServerTrace.Load() == nil {
		return nil, errors.New("video: first-readback requires the Frame Server measurement fixture")
	}
	if raw := os.Getenv("MYGO_FRAME_DELAY_MS"); raw != "" {
		ms, err := strconv.Atoi(raw)
		if err != nil || ms < 0 || ms > 1000 {
			return nil, fmt.Errorf("video: MYGO_FRAME_DELAY_MS must be within 0–1000")
		}
		delay = time.Duration(ms) * time.Millisecond
	}
	x := &mfFrameExperiment{delay: delay, independent: mode == "independent", trace: func(f frameTransfer) {
		if trace := frameServerTrace.Load(); trace != nil {
			event := FrameServerEvent{EngineID: f.id, At: f.at, PTS: time.Duration(f.pts) * 100,
				Width: f.w, Height: f.h, OK: f.ok, Closed: f.closed}
			if !f.closed {
				event.Elapsed, event.NativeElapsed, event.MutexElapsed = f.at.Sub(f.started), f.nativeElapsed, f.mutexElapsed
			}
			(*trace)(event)
		}
	}, startup: func(id uint64, stage string, value, count uint32) {
		if trace := frameServerTrace.Load(); trace != nil {
			(*trace)(FrameServerEvent{EngineID: id, At: time.Now(), StartupStage: stage, StartupValue: value, StartupCount: count})
		}
	}}
	x.gpuMode = gpuMode
	x.gpuProbe = gpuProbe != ""
	if frameServerTrace.Load() != nil {
		x.clockProbe = &mfStartClockProbe{}
	}
	if !x.independent {
		return newDefaultMFEngine(s, x)
	}
	frameServersClosing.Lock()
	previous := make([]<-chan struct{}, 0, len(frameServersClosing.workers))
	for done := range frameServersClosing.workers {
		previous = append(previous, done)
	}
	frameServersClosing.Unlock()
	worker := newFrameServer(func(stop <-chan struct{}) (frameServerBackend, error) {
		for _, done := range previous {
			select {
			case <-done:
			case <-stop:
				return nil, errFrameServerClosed
			}
		}
		select {
		case <-stop:
			return nil, errFrameServerClosed
		default:
		}
		x.stop = stop
		// Establish the worker's COM apartment before starting Media Foundation.
		hr, _, _ := procCoInitializeEx.Call(0, 0) // COINIT_MULTITHREADED
		x.noteStartup(0, "com", uint32(hr))
		if failed(hr) {
			return nil, fmt.Errorf("video: CoInitializeEx: %#x", uint32(hr))
		}
		x.noteStartup(0, "mf_begin", 0)
		if err := loadMediaFoundation(); err != nil {
			procCoUninitialize.Call()
			return nil, err
		}
		x.noteStartup(0, "mf_ready", 0)
		e, err := openMFEngine(s, x)
		if err != nil {
			procCoUninitialize.Call()
			return nil, err
		}
		return &mfFrameServerBackend{e}, nil
	})
	return &mfFrameServer{frameServer: worker}, nil
}

type mfFrameServer struct {
	*frameServer
	closing sync.Once
}

func (s *mfFrameServer) Close() error {
	s.closing.Do(func() {
		frameServersClosing.Lock()
		frameServersClosing.workers[s.done] = struct{}{}
		frameServersClosing.Unlock()
		s.frameServer.Close()
		go func() {
			<-s.done
			frameServersClosing.Lock()
			delete(frameServersClosing.workers, s.done)
			frameServersClosing.Unlock()
		}()
	})
	return nil
}

type mfFrameServerBackend struct{ *mfEngine }

func (e *mfFrameServerBackend) Close() error {
	defer procCoUninitialize.Call()
	return e.mfEngine.Close()
}
