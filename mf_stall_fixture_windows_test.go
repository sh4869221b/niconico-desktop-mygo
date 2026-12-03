//go:build mygo_mf_stall_observer && mygo_mf_stall_fixture && !mygo_measure58 && (amd64 || arm64)

package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/mfstall"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
)

var mfStallRun = make(chan chan error)

func TestMain(m *testing.M) {
	finished := make(chan int, 1)
	go func() { finished <- m.Run() }()
	select {
	case result := <-mfStallRun:
		result <- mygo.App.Run()
		os.Exit(<-finished)
	case code := <-finished:
		os.Exit(code)
	}
}

func TestMFStallOrdinaryPlayer(t *testing.T) {
	mode := os.Getenv("MYGO_MF_STALL_TRIAL")
	switch mode {
	case "":
		t.Skip("set MYGO_MF_STALL_TRIAL for an isolated Windows fixture")
	case "baseline", "observe", "inject":
	default:
		t.Fatal("expected baseline, observe, or inject")
	}
	scenario := os.Getenv("MYGO_MF_STALL_CASE")
	switch {
	case scenario == "":
	case scenario == "early-close" && mode != "inject":
	case scenario == "warm-flight" && mode != "baseline":
	default:
		t.Fatal("unsupported combination of fixture case and trial")
	}
	fixture := filepath.Join(t.TempDir(), "synthetic.mp4")
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-v", "error",
		"-f", "lavfi", "-i", "testsrc2=size=640x360:rate=30",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000",
		"-t", "12", "-c:v", "libx264", "-preset", "ultrafast", "-g", "30", "-pix_fmt", "yuv420p",
		"-c:a", "aac", fixture)
	if err := cmd.Run(); err != nil {
		t.Fatalf("generate the synthetic A/V fixture with FFmpeg: %v", err)
	}

	var recorder *mfstall.Recorder
	var output *os.File
	if mode != "baseline" {
		path := os.Getenv("MYGO_MF_STALL_REPORT")
		if !filepath.IsAbs(path) {
			t.Fatal("set MYGO_MF_STALL_REPORT to an absolute, unused local file path")
		}
		var err error
		output, err = os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal("could not reserve the report file")
		}
		defer output.Close()
		if scenario == "warm-flight" {
			recorder = mfstall.StartFixtureFlight()
		} else {
			recorder = mfstall.Start()
		}
		if recorder == nil {
			t.Fatal("an observation is already active")
		}
	}

	var runErr error
	var stage int
	var early bool
	mygo.App.SetName("MyGo MF scheduling fixture")
	mygo.App.WhenReady(func() {
		s, err := video.Open(fixture)
		if err != nil {
			runErr = errors.New("open synthetic file in Media Foundation")
			mygo.App.Quit()
			return
		}
		n := &nativePlayer{stream: s, cancel: func() {}, recorded: true, showComments: true}
		n.comments = makeDanmakuCues([]timedComment{
			{Body: "Fixture A", VposMs: 1500},
			{Body: "Fixture B", VposMs: 3000},
			{Body: "Fixture C", VposMs: 7500},
		})
		s.SetVolume(0.1)
		if !s.PrepareStart(time.Second) {
			runErr = errors.New("first-picture policy unavailable")
			s.Close()
			mygo.App.Quit()
			return
		}
		p := &playerWindow{native: n}
		b := &browser{player: p}
		var beforeWidth float32
		var queued bool
		// Controls use the normal player methods once the current view
		// returns. The fixture adds no periodic redraw or MF tick.
		queue := func(action func()) {
			queued = true
			go mygo.RunOnMain(func() {
				if p.native == n {
					action()
					queued = false
				}
			})
		}
		p.win = mygo.NewWindow(mygo.WindowOptions{Title: "MyGo MF scheduling fixture", Width: 960, Height: 660,
			Content: ui.View(func(c *ui.Context) {
				if scenario == "early-close" && !queued && p.win != nil {
					queue(func() {
						early = s.Preparing()
						p.win.Close()
					})
					return
				}
				b.drawPlayer(p, c)
				if n.status != "" {
					runErr = errors.New("native player reported a fixture failure")
					if !queued && p.win != nil {
						queue(p.win.Close)
					}
					return
				}
				if queued || p.win == nil || !s.Ready() || s.Preparing() {
					return
				}
				// drawPlayer stores its last confirmed position. Each
				// milestone is kept below the next target before a seek,
				// so a stale value cannot satisfy the post-seek gate.
				pos := n.retryAt
				if !n.handoffKnown {
					return
				}
				if scenario == "warm-flight" {
					recorder.ObserveFixtureFlight(pos, s.Buffering())
					if stage == 0 && pos >= 2*time.Second {
						if mode == "inject" {
							recorder.ArmSyntheticFixture(func() { time.Sleep(200 * time.Millisecond) })
						}
						stage = 1
					}
					if stage == 1 && pos >= 5*time.Second {
						stage = 6
						queue(p.win.Close)
					}
					return
				}
				switch stage {
				case 0:
					if pos >= 1300*time.Millisecond {
						if mode == "inject" {
							recorder.ArmSyntheticFixture(func() { time.Sleep(200 * time.Millisecond) })
						}
						stage = 1
					}
				case 1:
					if pos >= 2*time.Second && pos < 2700*time.Millisecond {
						stage = 2
						queue(func() { n.seek(3*time.Second, "fixture") })
					}
				case 2:
					if pos >= 3*time.Second && pos < 4*time.Second {
						beforeWidth, _ = c.Size()
						stage = 3
						queue(func() { p.win.SetSize(760, 560) })
					}
				case 3:
					width, _ := c.Size()
					if beforeWidth-width >= 80 && pos >= 4*time.Second && pos < 6*time.Second {
						mfstall.Begin(mfstall.ResizeObserved, 0).End(0)
						stage = 4
						queue(func() { s.Pause(); n.seek(7*time.Second, "fixture") })
					}
				case 4:
					if s.Paused() && pos >= 6900*time.Millisecond && pos <= 7100*time.Millisecond {
						stage = 5
						queue(s.Play)
					}
				case 5:
					if pos >= 8*time.Second {
						stage = 6
						queue(p.win.Close)
					}
				}
			})})
		p.win.OnClosed(func() {
			p.stopNative()
			mygo.App.Quit()
		})
		if scenario == "early-close" && !queued {
			queue(func() {
				early = s.Preparing()
				p.win.Close()
			})
		}
	})
	watchdog := time.AfterFunc(45*time.Second, func() {
		mygo.RunOnMain(func() {
			runErr = errors.New("fixture did not complete inside its watchdog")
			mygo.App.Quit()
		})
	})
	result := make(chan error)
	mfStallRun <- result
	appErr := <-result
	watchdog.Stop()
	var report mfstall.Report
	if recorder != nil {
		report = recorder.Stop()
		if err := json.NewEncoder(output).Encode(report); err != nil {
			t.Fatal("write bounded fixture report")
		}
	}
	if appErr != nil || runErr != nil {
		t.Fatalf("fixture stopped at stage %d: %v, %v", stage, appErr, runErr)
	}
	if scenario == "early-close" {
		if !early || recorder != nil && (report.Stages["close"].Calls != 1 || report.Stages["first-presented"].Calls != 0) {
			t.Fatal("fixture did not close before first presentation")
		}
		return
	}
	if stage != 6 {
		t.Fatalf("fixture failed to complete first picture, seeks, resize, resume and close: stage %d", stage)
	}
	if recorder == nil {
		return
	}
	if scenario == "warm-flight" {
		if report.Flight == nil || report.Flight.PendingLoss != 0 || report.Flight.Omitted != 0 ||
			report.Stages["first-presented"].Calls != 1 || report.Stages["dxgi-present"].SOK < 2 ||
			report.Stages["mf-tick"].Calls < 2 || report.Stages["danmaku-work"].Calls < 2 || report.WriterAttempts < 2 {
			t.Fatal("missing or incomplete warm fixture observations")
		}
		positive := 0
		for _, window := range report.Flight.Windows {
			if window.Signature == "injected-writer-post-transfer" {
				positive++
			}
		}
		if mode == "inject" && (report.Injected != 1 || positive != 1) ||
			mode == "observe" && (report.Injected != 0 || positive != 0) {
			t.Fatal("warm context did not separate injected and unforced trials")
		}
		return
	}
	if report.Stages["first-presented"].Calls != 1 || report.Stages["startup-seek"].SOK == 0 ||
		report.Stages["seek"].SOK < 2 || report.Stages["close"].Calls != 1 ||
		report.Stages["resize-observed"].Calls != 1 || report.LastWriterNS > report.Stages["close"].LastNS ||
		report.Stages["overlay-scene"].Calls == 0 || report.Stages["dxgi-present"].SOK == 0 ||
		report.WriterAttempts == 0 {
		t.Fatal("missing production path evidence")
	}
	if mode == "inject" {
		if err := checkMFStallInjection(report); err != nil {
			t.Fatal(err)
		}
	} else if report.Injected != 0 {
		t.Fatal("observation-only mode injected a hold")
	}
}
