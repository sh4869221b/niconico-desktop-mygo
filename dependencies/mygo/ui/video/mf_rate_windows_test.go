//go:build windows && amd64

package video

import (
	"math"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/egoist/mygo/internal/wait"
	"github.com/egoist/mygo/ui"
)

// The fake COM object implements rate methods only. MyGo also publishes
// the playback clock when creating the player, so supply that separately
// without calling unused entries in the fixture's vtable.
type rateTestEngine struct{ *mfEngine }

func (rateTestEngine) Duration() time.Duration { return 0 }
func (rateTestEngine) Position() time.Duration { return 0 }

func TestMediaFoundationPlaybackRate(t *testing.T) {
	supported, fail := true, false
	var queries, writes int
	var queriedRate, setRate float64
	vtable := [engineExIsRateSupported + 1]uintptr{
		engineExIsRateSupported: syscall.NewCallback(func(_, rate uintptr) uintptr {
			queries++
			queriedRate = math.Float64frombits(uint64(rate))
			if supported {
				return 1
			}
			return 0
		}),
		engineSetPlaybackRate: syscall.NewCallback(func(_, rate uintptr) uintptr {
			writes++
			setRate = math.Float64frombits(uint64(rate))
			if fail {
				return 0x80070057
			}
			return 0
		}),
	}
	obj := &struct{ vtable *uintptr }{&vtable[0]}
	var pin runtime.Pinner
	pin.Pin(obj)
	pin.Pin(&vtable[0])
	defer pin.Unpin()
	ptr := uintptr(unsafe.Pointer(obj))
	e := &mfEngine{engine: ptr, ex: ptr}
	p := ui.NewEngineVideoPlayer(rateTestEngine{e})
	if err := p.TrySetRate(1.5); err != nil || queriedRate != 1.5 || setRate != 1.5 || p.Rate() != 1.5 {
		t.Fatalf("1.5× not applied: query %g, write %g, current %g, err %v", queriedRate, setRate, p.Rate(), err)
	}
	supported = false
	if err := p.TrySetRate(0.75); err == nil || writes != 1 || queriedRate != 0.75 || p.Rate() != 1.5 {
		t.Fatalf("unsupported speed was written: queries %d, writes %d, current %g, err %v", queries, writes, p.Rate(), err)
	}
	supported, fail = true, true
	if err := p.TrySetRate(2); err == nil || writes != 2 || setRate != 2 || p.Rate() != 1.5 {
		t.Fatalf("failed change altered speed: writes %d, requested %g, current %g, err %v", writes, setRate, p.Rate(), err)
	}
}

// A local video-only fixture tests the real COM implementation and ABI,
// without relying on network access, an audio sink, or clock progression.
func TestMediaFoundationPlaybackRateOnLocalVideo(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	path, err := filepath.Abs(filepath.Join("testdata", "start-video.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	engine, err := newEngine(source{path: path, url: fileURL(path)})
	if err != nil {
		t.Fatal(err)
	}
	p := ui.NewEngineVideoPlayer(engine)
	defer p.Close()
	mf := engine.(*mfEngine)
	mf.PrepareStart(0)
	if !wait.Poll(func() bool {
		_, _, ready := mf.Frame(time.Now())
		if _, err := mf.State(); err != nil {
			t.Fatal(err)
		}
		return ready
	}) {
		t.Fatal("Media Foundation did not prepare the video-only fixture")
	}
	mf.PresentStart()

	const getPlaybackRate = 23 // IMFMediaEngine::GetPlaybackRate
	for _, rate := range []float64{1.5, 1} {
		if err := p.TrySetRate(rate); err != nil {
			t.Fatal(err)
		}
		// Wait for the native rate, rather than trusting the Go property or
		// assuming how long a host takes to apply an accepted change.
		if !wait.Poll(func() bool {
			if _, err := mf.State(); err != nil {
				t.Fatal(err)
			}
			return callGetDouble(mf.engine, getPlaybackRate) == rate
		}) {
			t.Fatalf("Media Foundation kept rate %g after selecting %g", callGetDouble(mf.engine, getPlaybackRate), rate)
		}
		if p.Rate() != rate || call(mf.engine, engineIsPaused) == 0 {
			t.Fatalf("changing to %g did not keep the engine paused", rate)
		}
	}
}
