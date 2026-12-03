//go:build amd64 && mygo_mfgpudiag && !mygo_measure58 && !mygo_measure60

package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
)

var runGPUDiagnosticWindow = make(chan chan error)

func TestMain(m *testing.M) {
	finished := make(chan int, 1)
	go func() { finished <- m.Run() }()
	select {
	case result := <-runGPUDiagnosticWindow:
		result <- mygo.App.Run()
		os.Exit(<-finished)
	case code := <-finished:
		os.Exit(code)
	}
}

func TestMFGPU1080p(t *testing.T) {
	mode := os.Getenv("MYGO_MF_GPU_1080P")
	switch mode {
	case "":
		t.Skip("set MYGO_MF_GPU_1080P to baseline or gpu")
	case "baseline", "gpu":
	default:
		t.Fatal("expected baseline or gpu")
	}
	for _, name := range []string{"MYGO_FRAME_SERVER", "MYGO_FRAME_DELAY_MS", "MYGO_UNCAPPED"} {
		if os.Getenv(name) != "" {
			t.Fatalf("unset %s before running the fixture", name)
		}
	}
	overlay := os.Getenv("MYGO_MF_GPU_DANMAKU")
	if overlay == "" {
		overlay = "off"
	}
	if overlay != "off" && overlay != "show" {
		t.Fatal("expected off or show")
	}
	danmaku := "hide"
	if overlay == "show" {
		danmaku = "show"
	}
	path := filepath.Join(t.TempDir(), "generated.mp4")
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-v", "error",
		"-f", "lavfi", "-i", "testsrc2=size=1920x1080:rate=30",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000",
		"-t", "28", "-c:v", "libx264", "-preset", "ultrafast", "-threads:v", "2",
		"-g", "30", "-pix_fmt", "yuv420p", "-c:a", "aac", path)
	if err := cmd.Run(); err != nil {
		t.Fatalf("generate fixture: %v", err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.New()
	_, err = io.Copy(hash, f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}

	recorder, disable := video.EnableMFGPUStats()
	defer disable()
	rows := make([]timedComment, 0, 224)
	for i := range cap(rows) {
		rows = append(rows, timedComment{Body: fmt.Sprintf("Generated comment %03d", i), VposMs: int64(i) * 125})
	}
	var owned *video.MFGPUFixture
	var p *playerWindow
	var runErr error
	var started, first, warm time.Time
	var firstPos, endPos time.Duration
	var reduced, closing, geometryChanged bool
	var client, viewport, picture ui.Rect
	defer func() { mfGPUFixture = nil }()
	mfGPUFixture = func(b *browser, p *playerWindow, n *nativePlayer) {
		n.loadingStream, n.recorded = false, true
		n.stagedComments = &nativeCommentData{rows: rows, cues: makeDanmakuCues(rows)}
		var stream *ui.VideoPlayer
		var err error
		if mode == "gpu" {
			owned, err = video.OpenMFGPUFixture(path, nil, nil)
			if err == nil {
				stream = owned.Player
			}
		} else {
			stream, err = video.Open(path)
		}
		if err != nil {
			n.failStream("generated MF playback failed")
			runErr = err
			return
		}
		b.attachNativeStream(p, n, stream, "Generated MF 1080p fixture")
	}

	mygo.App.SetName("MyGo generated MF 1080p fixture")
	mygo.App.WhenReady(func() {
		b := &browser{nativeVolume: 10, nativeDisplay: nativeDisplayPreferences{Danmaku: danmaku}, nativeQuality: qualityHigh}
		p = &playerWindow{mode: nativePlayback}
		b.player = p
		closeWindow := func(err error) {
			if !closing {
				closing, runErr = true, err
				go p.win.Close()
			}
		}
		p.win = mygo.NewWindow(mygo.WindowOptions{Width: 1100, Height: 720, Title: "Generated MF 1080p fixture",
			Content: ui.View(func(c *ui.Context) {
				now := time.Now()
				video.MFGPUView()
				n := p.native
				if n == nil || closing {
					return
				}
				b.drawPlayer(p, c)
				s := n.stream
				if runErr != nil || s == nil && !n.loadingStream {
					closeWindow(errors.New("ordinary UI did not open the generated movie"))
					return
				}
				if s == nil || !s.Ready() || s.Preparing() {
					return
				}
				if first.IsZero() {
					first = now
					if w, h := s.Size(); w != 1920 || h != 1080 {
						closeWindow(errors.New("first video frame must be 1920x1080"))
						return
					}
				}
				pos, confirmed := s.ConfirmedPosition()
				w, h := c.Size()
				bounds := ui.Rect{W: w, H: h}
				if warm.IsZero() {
					if confirmed && pos >= 3*time.Second && n.quality == qualityHigh && n.showComments == (overlay == "show") && (overlay == "off" || len(n.comments) > 0) &&
						n.commentViewport.W > 0 && n.commentViewport.H > 0 {
						firstPos, client, viewport = pos, bounds, n.commentViewport
						picture = videoBounds(viewport, 1920, 1080)
						reduced = c.Preferences().ReduceMotion
						warm = time.Now()
						recorder.Start(warm)
					}
					return
				}
				geometryChanged = geometryChanged || client != bounds || viewport != n.commentViewport ||
					reduced != c.Preferences().ReduceMotion || n.showComments != (overlay == "show") || n.quality != qualityHigh
				if s.Ended() || s.Paused() {
					closeWindow(errors.New("playback ended or paused inside the warm window"))
					return
				}
				if now.Sub(warm) >= 20*time.Second && confirmed {
					endPos = pos
					recorder.Finish(time.Now())
					closeWindow(nil)
				}
			})})
		p.win.OnClosed(func() {
			p.stopNative()
			mygo.App.Quit()
		})
		started = time.Now()
		b.loadNativePlayer(p, screenRoute{})
	})
	watchdog := time.AfterFunc(48*time.Second, func() {
		mygo.RunOnMain(func() {
			runErr = errors.New("1080p fixture timed out")
			if p != nil {
				p.win.Close()
			} else {
				mygo.App.Quit()
			}
		})
	})
	result := make(chan error)
	runGPUDiagnosticWindow <- result
	appErr := <-result
	watchdog.Stop()
	if owned != nil {
		select {
		case <-owned.Done():
			if runErr == nil {
				runErr = owned.CloseResult()
			}
		case <-time.After(5 * time.Second):
			t.Fatal("MF owner did not drain after window close")
		}
	}
	summary := recorder.Summary()
	obs := summary.Stages
	if appErr != nil || runErr != nil || geometryChanged || summary.GeometryChanged || summary.Overflow || !summary.MFHardware || !summary.RendererHardware ||
		first.IsZero() || first.Sub(started) > 20*time.Second || summary.End.Sub(warm) < 20*time.Second ||
		summary.End.Sub(warm) > 21*time.Second || obs["present_s_ok"].Count == 0 || (obs["overlay"].Count > 0) != (overlay == "show") || obs["mf_transfer"].Count == 0 ||
		summary.DuplicatePTS != 0 || summary.RewoundPTS != 0 {
		t.Errorf("unknown: invalid fixture window, startup, or native submission (app=%v fixture=%v)", appErr, runErr)
	}
	if mode == "gpu" && (obs["bridge"].Count == 0 || obs["adopt"].Count == 0 || obs["reader_copy"].Count == 0 ||
		obs["force_submission"].Count < obs["adopt"].Count-1 || obs["force_submission"].Count > obs["adopt"].Count+1) {
		t.Error("unknown: missing GPU completion or repeated submission evidence")
	}
	if mode == "baseline" && (obs["bridge"].Count+obs["adopt"].Count+obs["force_submission"].Count != 0) {
		t.Error("unknown: baseline unexpectedly entered the GPU owner path")
	}
	payload, err := json.Marshal(map[string]any{"mode": mode, "fixture_sha256": fmt.Sprintf("%x", hash.Sum(nil)), "decoded_width": 1920, "decoded_height": 1080, "requested_quality": "high", "danmaku": overlay,
		"client_dip": client, "video_viewport_dip": viewport, "video_picture_dip": picture, "reduced_motion": reduced,
		"geometry_changed": geometryChanged, "generated_comments": len(rows), "startup_ready_ms": first.Sub(started).Seconds() * 1000,
		"position_start_sec": firstPos.Seconds(), "position_end_sec": endPos.Seconds(),
		"warm_start_unix_ms": summary.Start.UnixMilli(), "warm_end_unix_ms": summary.End.UnixMilli(), "warm": summary})
	if err != nil {
		t.Fatal(err)
	}
	fmt.Printf("MYGO_GPU_1080P %s\n", payload)
}
