//go:build windows && amd64

package video

import (
	"math"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/internal/media"
	"github.com/egoist/mygo/internal/wait"
)

func TestMediaFoundationPreparesInitialPicture(t *testing.T) {
	for _, fixture := range []string{"start-video.mp4", "start-av.mp4"} {
		for _, at := range []time.Duration{0, 1200 * time.Millisecond} {
			t.Run(fixture+"/"+at.String(), func(t *testing.T) {
				runtime.LockOSThread()
				defer runtime.UnlockOSThread()
				path, err := filepath.Abs(filepath.Join("testdata", fixture))
				if err != nil {
					t.Fatal(err)
				}
				engine, err := newEngine(source{path: path, url: fileURL(path)})
				if err != nil {
					t.Fatal(err)
				}
				defer engine.Close()
				mf := engine.(*mfEngine)
				mf.PrepareStart(at)
				mf.SetMuted(false)
				var pic media.Picture
				if !wait.Poll(func() bool {
					// Poll on the test's locked OS thread for Media Foundation and Direct3D.
					if call(mf.engine, engineGetMuted) == 0 {
						t.Fatal("audio gate opened before receiving a frame")
					}
					var ready bool
					pic, _, ready = mf.Frame(time.Now())
					if _, err := mf.State(); err != nil {
						if fixture == "start-av.mp4" && strings.Contains(err.Error(), "0xc00d36fa") {
							t.Skipf("no Windows audio sink: %v", err)
						}
						t.Fatal(err)
					}
					return ready
				}) {
					t.Fatalf("no target picture after %v: phase %v, state %d, position %f, target %v",
						wait.Guard, mf.start.phase, call(mf.engine, engineGetReadyState), callGetDouble(mf.engine, engineGetCurrentTime), mf.start.target)
				}
				pix := pic.RGBA(nil)
				if len(pix) != 64*48*4 || at == 0 && pix[0] < 180 || at != 0 && pix[2] < 180 {
					t.Fatal("decoded picture did not match the initial position")
				}
				position := callGetDouble(mf.engine, engineGetCurrentTime)
				if math.IsNaN(position) || math.Abs(position-at.Seconds()) > 0.016 ||
					call(mf.engine, engineIsPaused) == 0 {
					t.Fatalf("clock moved before presentation: %fs, requested %s", position, at)
				}
				mf.PresentStart()
				if call(mf.engine, engineGetMuted) != 0 || call(mf.engine, engineIsPaused) == 0 {
					t.Fatal("presentation did not restore sound while leaving playback paused")
				}
			})
		}
	}
}

func TestMediaFoundationStartRejectsStalePictureAndMovingClock(t *testing.T) {
	at := 2 * time.Second
	if !mfStartMatches(at, 2, 19_900_000) ||
		mfStartMatches(at, 2, 0) ||
		mfStartMatches(at, 2, 25_000_000) ||
		mfStartMatches(at, 2.1, 20_000_000) {
		t.Fatal("startup frame must belong to the requested paused position")
	}
}

func TestMediaFoundationAcceptsTargetFrameBeforeSeekNotification(t *testing.T) {
	start := mfStart{target: 2 * time.Second, phase: startSeeking}
	if start.acceptPicture(2, 0, func() bool {
		t.Fatal("transferred a stale pre-seek frame")
		return true
	}) || start.phase != startSeeking {
		t.Fatal("stale frame completed startup")
	}
	if start.acceptPicture(2, 20_000_000, func() bool { return false }) || start.phase != startSeeking {
		t.Fatal("startup completed before a successful picture transfer")
	}
	if !start.acceptPicture(2, 20_000_000, func() bool { return true }) || start.phase != startReady {
		t.Fatal("discarded a valid target frame while the seeked notification was pending")
	}
	// The delayed startup notification arrives after PresentStart cleared
	// the startup state. It must not advance a paused picture by one frame.
	engine := &mfEngine{}
	engine.event(eventSeeked, 0, 0)
	if engine.seekEvents != 1 || engine.landed {
		t.Fatal("the startup seek notification armed a normal playback frame step")
	}
	engine.seekSince = time.Now()
	engine.seekTo = 20 * time.Second
	if pos := engine.Position(); pos != engine.seekTo {
		t.Fatalf("the slider should still show the requested position, got %v", pos)
	}
	if _, ok := engine.ConfirmedPosition(); ok {
		t.Fatal("the requested position is not shareable as a confirmed resume point")
	}
	engine.event(eventSeeked, 0, 0)
	if engine.seekEvents != 2 || !engine.landed || !engine.seekSince.IsZero() {
		t.Fatal("the normal playback seek did not arm its frame step")
	}
}

func TestMediaFoundationRetriesRepeatedPostPrerollFrameOnce(t *testing.T) {
	s := mfStart{phase: startSeeking, prerolled: true}
	const clock, pts = 0.033333, 333333
	if s.needsReseek(clock, pts) {
		t.Fatal("interrupted a pending seek")
	}
	s.phase = startPaused
	if s.acceptPicture(clock, pts, func() bool {
		t.Fatal("transferred a frame after the requested start")
		return true
	}) || s.needsReseek(clock, pts) {
		t.Fatal("did not wait for the engine to settle")
	}
	if !s.needsReseek(clock, pts) {
		t.Fatal("ignored repeated fresh frame after seek to zero completed")
	}
	s.reseeked = true
	if s.needsReseek(clock, pts) || s.needsReseek(clock, pts) {
		t.Fatal("retried more than once")
	}
	s.phase = startSeeking
	if !s.acceptPicture(0, 0, func() bool { return true }) || s.phase != startReady {
		t.Fatal("did not accept the initial frame on retry")
	}
}

func TestMediaFoundationKeepsNormalStartAndResume(t *testing.T) {
	s := mfStart{phase: startPaused, prerolled: true}
	for _, pts := range []int64{333333, 666666, 999999} {
		if s.needsReseek(0.033333, pts) {
			t.Fatal("retried while frames were changing")
		}
	}
	for range 2 {
		if s.needsReseek(0.016, 999999) {
			t.Fatal("retried with the clock inside tolerance")
		}
	}
	s.target = time.Second
	if s.needsReseek(1.033333, 10333333) || s.needsReseek(1.033333, 10333333) {
		t.Fatal("changed the resume seek")
	}
	s.stepped = true
	if !s.needsReseek(1.033333, 10333333) {
		t.Fatal("lost recovery after a frame step")
	}
}
