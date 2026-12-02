//go:build mygo_experiment_mpv

package video

import (
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
	"unsafe"

	"github.com/egoist/mygo/internal/media"
)

func TestMPVTerminalSeparatesEndedPropertyClosedAndEndFile(t *testing.T) {
	e := &mpvEngine{terminal: &MPVTerminal{}, terminalOrigin: time.Now(), shown: -1}
	flag := int32(1)
	property := mpvEventProperty{format: mpvFormatFlag, data: unsafe.Pointer(&flag)}
	e.handleEvent(&mpvEvent{id: mpvEventPropertyChange, cookie: mpvPropEOF, data: unsafe.Pointer(&property)})
	state, _ := e.State()
	s := e.terminalSnapshot()
	if state != media.Ended || !s.EOFKnown || !s.EOF || s.Closed || s.EndFileEvents != 0 {
		t.Fatalf("property path: %v %+v", state, s)
	}
	if s.EOFTrueNS == nil || *s.EOFTrueNS > s.SnapshotNS || s.EndFileNS != nil {
		t.Fatalf("EOF must have the property event's timestamp, never an inferred END_FILE: %+v", s)
	}
	e.handleEvent(&mpvEvent{id: mpvEventPropertyChange, cookie: mpvPropEOF, data: unsafe.Pointer(&property)})
	if again := e.terminalSnapshot(); again.EOFTrueNS != s.EOFTrueNS {
		t.Fatal("repeated true replaced the observed transition time")
	}
	flag = 0
	e.handleEvent(&mpvEvent{id: mpvEventPropertyChange, cookie: mpvPropEOF, data: unsafe.Pointer(&property)})
	e.closed = true
	state, _ = e.State()
	s = e.terminalSnapshot()
	if state != media.Ended || !s.Closed || s.EOF || s.EOFTrueNS != nil || s.EndFileEvents != 0 {
		t.Fatalf("closed path: %v %+v", state, s)
	}
	e.closed = false
	end := mpvEndFile{reason: 0}
	e.handleEvent(&mpvEvent{id: mpvEventEndFile, data: unsafe.Pointer(&end)})
	state, _ = e.State()
	s = e.terminalSnapshot()
	if state == media.Ended || !s.EndFileData || s.EndFileReason != 0 || s.EndFileEvents != 1 {
		t.Fatalf("event path: %v %+v", state, s)
	}
	end.reason, end.status = mpvEndFileError, -13
	e.handleEvent(&mpvEvent{id: mpvEventEndFile, data: unsafe.Pointer(&end)})
	state, _ = e.State()
	s = e.terminalSnapshot()
	if state != media.Failed || !s.EngineError || s.EndFileReason != 4 || s.EndFileError != -13 {
		t.Fatalf("error path: %v %+v", state, s)
	}
}

func TestD3D11MPVPlayback(t *testing.T) {
	root, dll := os.Getenv("MYGO_LIBMPV_TEST_FIXTURE"), os.Getenv("MYGO_LIBMPV_DLL")
	if root == "" || dll == "" {
		t.Skip("set MYGO_LIBMPV_TEST_FIXTURE and MYGO_LIBMPV_DLL on a Windows D3D11/WASAPI host")
	}
	server := httptest.NewServer(http.FileServer(http.Dir(root)))
	defer server.Close()

	// First verify decoded sound and a picture on the requested HW path.
	// Then reopen another HLS quality with volume, mute and position restored.
	var resume time.Duration
	t.Run("request-hardware", func(t *testing.T) {
		e := openTestMPV(t, server.URL+"/high/index.m3u8", dll, true)
		defer closeTestMPV(t, e)
		e.SetVolume(0.28)
		e.PrepareStart(3 * time.Second)
		red := waitMPV(t, e, func(pic media.Picture, d D3D11MPVStats) bool {
			return pic.W == 1920 && pic.H == 1080 && d.Decoder != "" && d.VideoOut == "libmpv" &&
				nearMPVTime(e, 3*time.Second) && mpvBorder(pic, true)
		})
		if red.FirstPresented || red.Rendered == 0 {
			t.Fatalf("unexpected pre-presentation state: %+v", red)
		}
		if red.Decoder != "d3d11va" && red.Decoder != "no" ||
			os.Getenv("MYGO_LIBMPV_REQUIRE_HWDEC") == "1" && red.Decoder != "d3d11va" {
			t.Fatalf("unexpected active decoder %q", red.Decoder)
		}
		e.PresentStart()
		e.Play()
		playing := waitMPV(t, e, func(_ media.Picture, d D3D11MPVStats) bool {
			return d.FirstPresented && d.AudioOut == "wasapi" && d.AudioClock && d.AudioPTS > 3500*time.Millisecond &&
				d.AVSyncKnown && math.Abs(d.AVSync.Seconds()) < 0.25 && d.Volume == 28 && d.Rendered > red.Rendered
		})
		t.Logf("%s, hardware requested, active=%s, %dx%d, audio=%s, audio PTS=%s, A/V delta=%s",
			playing.Version, playing.Decoder, playing.Width, playing.Height, playing.AudioOut, playing.AudioPTS, playing.AVSync)
		e.Pause()
		e.Seek(7 * time.Second)
		blue := waitMPV(t, e, func(pic media.Picture, d D3D11MPVStats) bool {
			return nearMPVTime(e, 7*time.Second) && d.Rendered > red.Rendered && mpvBorder(pic, false)
		})
		resume = blue.Position
		e.SetMuted(true)
		waitMPV(t, e, func(_ media.Picture, d D3D11MPVStats) bool { return d.Muted })
	})
	if t.Failed() {
		return
	}
	t.Run("reopen-lower-quality-with-software-decode", func(t *testing.T) {
		e := openTestMPV(t, server.URL+"/economy/index.m3u8", dll, false)
		defer closeTestMPV(t, e)
		e.SetVolume(0.28)
		e.SetMuted(true)
		e.PrepareStart(resume)
		waitMPV(t, e, func(pic media.Picture, d D3D11MPVStats) bool {
			return pic.W == 640 && pic.H == 360 && d.Decoder == "no" && !d.HardwareRequested &&
				nearMPVTime(e, resume) && d.Muted && d.Volume == 28 && mpvBorder(pic, false)
		})
		e.PresentStart()
		e.SetMuted(false)
		e.Seek(11 * time.Second)
		waitMPV(t, e, func(pic media.Picture, d D3D11MPVStats) bool {
			return !d.Muted && nearMPVTime(e, 11*time.Second) && mpvBorder(pic, true)
		})
		e.Seek(71 * time.Second)
		e.Play()
		waitMPV(t, e, func(_ media.Picture, _ D3D11MPVStats) bool {
			state, _ := e.State()
			return state == media.Ended
		})
	})
}

func openTestMPV(t *testing.T, url, dll string, hardware bool) *mpvEngine {
	t.Helper()
	e, err := newMPVEngine(url, dll, hardware, time.Time{}, false)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func closeTestMPV(t *testing.T, e *mpvEngine) {
	t.Helper()
	if err := e.Close(); err != nil {
		t.Error(err)
	}
	select {
	case <-e.done:
	case <-time.After(15 * time.Second):
		t.Error("libmpv did not release its client and DLL")
	}
}

func waitMPV(t *testing.T, e *mpvEngine, condition func(media.Picture, D3D11MPVStats) bool) D3D11MPVStats {
	t.Helper()
	wake := make(chan struct{}, 1)
	e.SetWake(func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	})
	defer e.SetWake(nil)
	deadline := time.After(30 * time.Second)
	for {
		picture, _, _ := e.Frame(time.Now())
		if _, err := e.State(); err != nil {
			t.Fatal(err)
		}
		stats := e.diagnostics()
		if condition(picture, stats) {
			return stats
		}
		select {
		case <-wake:
		case <-deadline:
			t.Fatalf("playback condition not reached (%dx%d): %+v", picture.W, picture.H, stats)
		}
	}
}

func nearMPVTime(e *mpvEngine, target time.Duration) bool {
	position, ok := e.ConfirmedPosition()
	return ok && math.Abs((position-target).Seconds()) <= 0.25
}

func mpvBorder(p media.Picture, red bool) bool {
	if p.RGBA == nil {
		return false
	}
	pixels := p.RGBA(nil)
	offset := (p.W*3 + 12) * 4
	if len(pixels) < offset+4 {
		return false
	}
	r, g, b := pixels[offset], pixels[offset+1], pixels[offset+2]
	return g < 100 && (red && r > 150 && b < 100 || !red && b > 150 && r < 100)
}
