//go:build mygo_experiment_mpv

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
	"github.com/sh4869221b/niconico-desktop-mygo/internal/mpvfixture"
)

// The diagnostic switch runs before browser.start. It never creates a browser,
// accesses the app's account/profile or accepts an external media location.
const mpvFixtureBuilt = true

func runMPVFixture(args []string) bool {
	if plan, handled, err := parseGuestPlan(args); handled {
		if err != nil {
			fmt.Fprintln(os.Stderr, "invalid guest diagnostic arguments")
			os.Exit(2)
		}
		r := runGuestWindow(plan)
		exit := r.classify(plan)
		if json.NewEncoder(os.Stdout).Encode(r) != nil {
			os.Exit(1)
		}
		if exit != 0 {
			os.Exit(exit)
		}
		return true
	}
	if len(args) > 0 && (args[0] == "--libmpv-eos-fixture" || strings.HasPrefix(args[0], "--libmpv-eos-fixture=")) {
		if len(args) != 2 || args[0] != "--libmpv-eos-fixture" || !eosCase(args[1]) {
			fmt.Fprintln(os.Stderr, "--libmpv-eos-fixture control|rewind|offset|declaration")
			os.Exit(2)
		}
		var r eosReceipt
		r.Result = runMPVFixtureWindow(args[1], "", &r)
		r.classify()
		_ = json.NewEncoder(os.Stdout).Encode(r)
		// A reproduced short cursor is a diagnostic finding, never playback success.
		if r.PlaybackGate == "early-cursor-reproduced" {
			os.Exit(3)
		}
		if r.PlaybackGate != "twelve-second-media-observed" {
			os.Exit(1)
		}
		return true
	}
	if len(args) > 0 && (args[0] == "--libmpv-gpu-fixture" || strings.HasPrefix(args[0], "--libmpv-gpu-fixture=")) {
		if len(args) != 2 || args[0] != "--libmpv-gpu-fixture" {
			invalidGPUArgs()
		}
		if _, ok := mpvfixture.GPUOption(args[1]); !ok {
			invalidGPUArgs()
		}
		r := runMPVFixtureWindow(mpvfixture.CommonGPU, args[1], nil)
		qualification := r.QualifyGPU()
		_ = json.NewEncoder(os.Stdout).Encode(struct {
			mpvfixture.Result
			mpvfixture.PathQualification
			PictureOK, EndOK bool
		}{r, qualification, r.CommonPictureOK(), r.CommonEndOK()})
		if !qualification.ModePassed {
			os.Exit(1)
		}
		return true
	}
	if len(args) == 0 || args[0] != "--libmpv-fixture" && !strings.HasPrefix(args[0], "--libmpv-fixture=") {
		return false
	}
	if args[0] != "--libmpv-fixture" || len(args) != 2 || !mpvfixture.ValidCase(args[1]) {
		fmt.Fprintln(os.Stderr, "--libmpv-fixture balanced|timestamp-reset")
		os.Exit(2)
	}
	report := runMPVFixtureWindow(args[1], "", nil)
	_ = json.NewEncoder(os.Stdout).Encode(struct {
		mpvfixture.Result
		PictureOK, WASAPIClockOK bool
		EndClass                 string
		Pass                     bool
	}{report, report.PictureOK(), report.ClockOK(), report.EndClass(), report.Pass()})
	if !report.Pass() {
		os.Exit(1)
	}
	return true
}

func invalidGPUArgs() {
	fmt.Fprintln(os.Stderr, "--libmpv-gpu-fixture native|copyback|software")
	os.Exit(2)
}

func runMPVFixtureWindow(scenario, mode string, evidence *eosReceipt) mpvfixture.Result {
	r := mpvfixture.Result{Case: scenario, Stop: "fixture-setup"}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var hls *mpvfixture.Server
	var err error
	option, gpu := mpvfixture.GPUOption(mode)
	var port uint16
	if evidence != nil {
		s, err := openPinnedEOS(scenario)
		if err != nil {
			fmt.Fprintln(os.Stderr, "pinned fixture unavailable")
			return r
		}
		defer s.server.Close()
		port = s.port
		r.GPU.Requested, r.GPU.AssetSHA256 = "native", eosFixtureSHA
	} else if gpu {
		r.GPU.Requested = mode
		hls, err = mpvfixture.OpenCommon(ctx)
	} else {
		hls, err = mpvfixture.Open(ctx, scenario)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return r
	}
	if hls != nil {
		defer hls.Close()
		r.GPU.AssetSHA256 = hls.Digest
		port = hls.Port
	}

	var playback *video.MPVFixturePlayback
	var timer *time.Timer
	var finished bool
	var firstPicture time.Time
	finish := func(reason string) {
		if finished {
			return
		}
		finished = true
		r.Stop = reason
		if timer != nil {
			timer.Stop()
		}
		if playback == nil {
			return
		}
		d, t := playback.Stats(), playback.Terminal()
		r.GPU.Path = d.GPU
		if evidence != nil {
			evidence.Epochs = d.Epochs
		}
		r.SourceWidth, r.SourceHeight = d.SourceWidth, d.SourceHeight
		r.Width, r.Height, r.RenderWrites, r.RasterRequests = d.Width, d.Height, d.Rendered, d.RasterRequests
		r.FirstImagePresented, r.MarkerRed, r.MarkerBlue = d.FirstPresented, d.MarkerRed, d.MarkerBlue
		r.AudioOut, r.VideoOut, r.Decoder = d.AudioOut, d.VideoOut, d.Decoder
		r.AudioSamples, r.MinAudioMS, r.MaxAudioMS = d.AudioSamples, d.MinAudioPTS.Milliseconds(), d.MaxAudioPTS.Milliseconds()
		r.EOFKnown, r.EOF, r.ClosedAtStop, r.EngineError = t.EOFKnown, t.EOF, t.Closed, t.EngineError
		r.DurationKnown, r.DurationMS, r.PositionKnown, r.PositionMS = t.DurationKnown, t.DurationMS, t.PositionKnown, t.PositionMS
		r.EndEvents, r.EndData, r.EndReason, r.EndError = t.EndFileEvents, t.EndFileData, t.EndFileReason, t.EndFileError
		playback.Player.Close()
	}
	mygo.App.SetName("MyGo libmpv synthetic fixture")
	mygo.App.WhenReady(func() {
		if evidence != nil {
			playback, err = video.OpenD3D11MPVEOSFixture(port, os.Getenv("MYGO_LIBMPV_DLL"))
		} else if gpu {
			playback, err = video.OpenD3D11MPVGPUFixture(port, os.Getenv("MYGO_LIBMPV_DLL"), option)
		} else {
			playback, err = video.OpenD3D11MPVFixture(port, os.Getenv("MYGO_LIBMPV_DLL"))
		}
		if err != nil {
			var setup *video.MPVFixtureSetupError
			if errors.As(err, &setup) {
				r.GPU.SetupStage, r.GPU.Path = setup.Stage, setup.Path
			}
			fmt.Fprintln(os.Stderr, err)
			finish("backend-setup")
			mygo.App.Quit()
			return
		}
		s := playback.Player
		s.SetVolume(0.12)
		if !s.PrepareStart(0) {
			finish("first-image-gate-unavailable")
			mygo.App.Quit()
			return
		}
		n := syntheticMPVPlayer(s)
		if gpu {
			n.comments = append(n.comments, makeDanmakuCues([]timedComment{{Body: "合成 D", VposMs: 13000}})...)
		}
		var seekAt time.Time
		resumed := false
		var terminalAt time.Time
		w := mygo.NewWindow(mygo.WindowOptions{
			Title: "MyGo · libmpv 0.42 D3D11 · " + scenario, Width: 720, Height: 440,
			Content: ui.View(func(c *ui.Context) {
				if finished {
					return
				}
				pos := s.Position()
				if evidence != nil && firstPicture.IsZero() && playback.Stats().FirstPresented {
					firstPicture = time.Now()
				}
				if drawSyntheticMPV(c, n, pos) {
					r.OverlayBuilds++
					if gpu && resumed && pos >= 13*time.Second {
						r.GPU.OverlayAfterSeek++
					}
				}
				if gpu && seekAt.IsZero() && pos >= 3300*time.Millisecond && pos%time.Second > 300*time.Millisecond && pos%time.Second < 800*time.Millisecond {
					// Pause on the long maroon portion, then use the same precise
					// seek as the timeline control. Hold the short white flash so
					// GUI cadence cannot make a software control miss it.
					seekAt = time.Now()
					s.Pause()
					n.seek(12050*time.Millisecond, "fixture")
				}
				if gpu && !seekAt.IsZero() && !resumed {
					p := playback.Stats().GPU
					r.GPU.HeldFlash = s.Paused() && p.BackendPaused && p.SeekConfirmed && p.Flash
					if r.GPU.HeldFlash || time.Since(seekAt) > 2500*time.Millisecond {
						resumed = true
						s.Play()
					} else {
						c.After(50 * time.Millisecond)
					}
				}
				t := playback.Terminal()
				if s.Err() != nil || t.EngineError || s.Ended() || t.EOFKnown && t.EOF || t.EndFileEvents > 0 {
					// Allow final property/event notifications to drain before close; never
					// read a zero END_FILE reason as an event that has not arrived.
					if terminalAt.IsZero() {
						terminalAt = time.Now()
						if evidence != nil && !firstPicture.IsZero() {
							evidence.StartToTerminalKnown = true
							evidence.FirstPictureToTerminalMS = terminalAt.Sub(firstPicture).Milliseconds()
						}
					}
					if time.Since(terminalAt) >= 250*time.Millisecond {
						finish("terminal")
						go mygo.App.Quit()
					} else {
						c.After(50 * time.Millisecond)
					}
				}
			}),
		})
		w.OnClosed(func() { finish("window-close"); mygo.App.Quit() })
		timer = time.AfterFunc(28*time.Second, func() {
			mygo.RunOnMain(func() {
				if !finished {
					finish("timeout")
					mygo.App.Quit()
				}
			})
		})
		w.Show()
	})
	if err := mygo.App.Run(); err != nil {
		finish("gui-setup")
		fmt.Fprintln(os.Stderr, err)
	}
	if !finished {
		finish("window-close")
	}
	if playback != nil {
		select {
		case <-playback.Done:
			r.Released = true
		case <-time.After(3 * time.Second):
		}
	}
	return r
}
