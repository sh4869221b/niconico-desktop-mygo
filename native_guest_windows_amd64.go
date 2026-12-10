//go:build mygo_experiment_mpv

package main

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
)

// The outer launcher supervises the process if GUI or driver shutdown blocks.
// All state below except the independently locked observers belongs to the UI.
func runGuestWindow(p guestPlan) (r guestReceipt) {
	origin := time.Now()
	now := func() int64 { return time.Since(origin).Milliseconds() }
	defer func() { r.WallToReturnMS = now() }()
	r.Backend, r.Input, r.RequestedQuality = p.Mode, guestPublicID, "High"
	if p.Control != "" {
		r.Input, r.RequestedQuality, r.ControlSHA256 = p.Control, "fixed-synthetic", eosFixtureSHA
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	relay := &hlsTerminalEvidence{origin: origin}
	local, err := startGuestRelay(ctx, p, relay)
	if err != nil {
		r.Stop = err.Error()
		return r
	} // finite classes from startGuestRelay only

	var player *ui.VideoPlayer
	var native *video.MPVFixturePlayback
	var snapshot func() video.GuestEvidence
	var mfLedger video.GuestLedger
	var startup, guard, drain *time.Timer
	var decided, closed bool
	finish := func() {
		if closed {
			return
		}
		closed = true
		for _, timer := range []*time.Timer{startup, guard, drain} {
			if timer != nil {
				timer.Stop()
			}
		}
		// Freeze all observations before closing. Only the actual close marker
		// and Done acknowledgement are read after this point.
		if native != nil {
			r.Clocks = snapshot()
			d := native.Stats()
			path := d.GPU
			out := r.Clocks.Now.Output
			r.Path = guestGraphics{Selected: path.Selected.LUID, Producer: path.Producer.LUID, Consumer: path.Consumer.LUID,
				Adapter: path.AdapterKind(), Capability: path.H264NV12Capability, Decoder: path.LastObserved.Class(), ContainerMilliFPS: int64(path.ContainerFPS*1000 + 0.5),
				NativeWrites: out.NativeWrites, OtherDecodeWrites: out.SoftwareOrCopyWrites, RasterRequests: d.RasterRequests,
				MarkerProbes: path.ProbeAttempts + uint64(d.Epochs.Attempts), Changed: path.DecodeChanged, SameAdapter: path.SameAdapterLUID()}
			r.Path.NativeConfirmed = r.Path.SameAdapter && r.Path.Adapter == "driver-hardware-adapter" && r.Path.Capability == "supported" &&
				r.Path.Decoder == "native-d3d11va" && r.Path.NativeWrites > 0 && !r.Path.Changed && r.Path.OtherDecodeWrites == 0 &&
				r.Path.RasterRequests == 0 && r.Path.MarkerProbes == 0 && d.VideoOut == "libmpv"
			r.WASAPI = d.AudioOut == "wasapi"
			a := r.Clocks.Ranges[video.GuestAudio]
			r.AudioClockAdvanced = a.Valid >= 2 && a.MaxMS-a.MinMS >= 500
			r.BackendError = r.BackendError || native.Terminal().EngineError
			r.SeekIssued = path.SeekIssued
		} else {
			r.Clocks = mfLedger.Data
		}
		if player != nil {
			player.Close()
			if native == nil {
				r.Cleanup = true
			}
		} // synchronous stock MF Close returned
	}
	decide := func(reason string) {
		if decided {
			return
		}
		decided = true
		r.Stop, r.WallToDecisionMS = reason, now()
		r.Relay = relay.snapshot()
		if player != nil {
			r.AppEnded, r.BackendError = player.Ended(), player.Err() != nil
			if pos, ok := player.ConfirmedPosition(); ok {
				r.CursorAtDecisionMS = new(pos.Milliseconds())
			}
			r.BackendDurationMS = player.Duration().Milliseconds()
		}
		if native != nil {
			t := native.Terminal()
			r.EOFKnown, r.EOF, r.ClosedAtDecision = t.EOFKnown, t.EOF, t.Closed
			r.BackendError = r.BackendError || t.EngineError
			// time-pos at decision and independent EOF callback snapshot both
			// carry their own timing; neither is the timestamp of a media packet.
			if t.PositionKnown {
				r.CursorAtDecisionMS = new(t.PositionMS)
			}
			if t.DurationKnown {
				r.BackendDurationMS = t.DurationMS
			} else {
				r.BackendDurationMS = 0
			}
		}
		if reason == "terminal" && native != nil {
			drain = time.AfterFunc(250*time.Millisecond, func() { mygo.RunOnMain(func() { finish(); mygo.App.Quit() }) })
		} else {
			finish()
			go mygo.App.Quit()
		}
	}
	mygo.App.SetName("MyGo guest timeline evidence")
	mygo.App.WhenReady(func() {
		if p.Mode == "native" {
			native, snapshot, err = video.OpenD3D11GuestEvidence(local, os.Getenv("MYGO_LIBMPV_DLL"), origin)
			if err == nil {
				player = native.Player
			} else {
				var stage *video.MPVFixtureSetupError
				if errors.As(err, &stage) {
					r.SetupStage = stage.Stage
				}
			}
		} else {
			player, err = video.OpenURL(local)
		}
		if err != nil {
			decide("backend-setup")
			return
		}
		player.SetVolume(0.12)
		if !player.PrepareStart(0) {
			decide("first-image-gate-unavailable")
			return
		}
		n := syntheticMPVPlayer(player)
		runtimeLimit := 12 * time.Minute
		if p.Control != "" {
			runtimeLimit = 30 * time.Second
		}
		guard = time.AfterFunc(max(time.Millisecond, runtimeLimit-time.Since(origin)), func() { mygo.RunOnMain(func() { decide("wall-deadline") }) })
		startup = time.AfterFunc(20*time.Second, func() {
			mygo.RunOnMain(func() {
				if r.AppFirstPictureWallMS == nil {
					decide("first-image-deadline")
				}
			})
		})
		w := mygo.NewWindow(mygo.WindowOptions{Title: "MyGo · guest timeline · " + p.Mode, Width: 720, Height: 440,
			Content: ui.View(func(c *ui.Context) {
				if decided {
					return
				}
				width, height := c.Size()
				if r.WindowWidthDIP == 0 {
					r.WindowWidthDIP, r.WindowHeightDIP = width, height
				} else if width != r.WindowWidthDIP || height != r.WindowHeightDIP {
					r.WindowChanged = true
				}
				position := player.Position()
				if drawSyntheticMPV(c, n, position) {
					r.OverlayBuilds++
				}
				if player.Ready() && !player.Preparing() {
					if r.AppFirstPictureWallMS == nil {
						r.AppFirstPictureWallMS = new(now())
						startup.Stop()
					}
					if player.Paused() && !player.Ended() {
						r.PausedByUser = true
					}
				}
				pos, known := player.ConfirmedPosition()
				if native != nil {
					// video-params/w,h are decoded dimensions, independent of the UI rectangle.
					d := native.Stats()
					if d.SourceWidth > 0 && d.SourceHeight > 0 {
						r.DecodedWidth, r.DecodedHeight = d.SourceWidth, d.SourceHeight
					}
				} else {
					// Stock MF allocates each delivered picture to GetNativeVideoSize.
					if w, h := player.Size(); player.Ready() && w > 0 && h > 0 {
						r.DecodedWidth, r.DecodedHeight = w, h
					}
					mfLedger.Clock(video.GuestCursor, now(), pos.Milliseconds(), known)
				}
				if player.Err() != nil {
					decide("backend-error")
					return
				}
				if native != nil {
					t := native.Terminal()
					if t.EngineError {
						decide("backend-error")
						return
					}
					if t.Closed {
						decide("engine-closed")
						return
					}
					if t.EOFKnown && t.EOF || t.EndFileEvents > 0 {
						decide("terminal")
						return
					}
				}
				if player.Ended() {
					decide("terminal")
					return
				}
				if r.PausedByUser {
					decide("user-pause")
					return
				}
				if p.Control == "" && r.DecodedWidth > 0 && (r.DecodedWidth != 640 || r.DecodedHeight != 480) {
					decide("resolution-changed")
					return
				}
				if p.Control == "" && known && pos >= 660*time.Second {
					decide("crossed-660")
				}
			})})
		w.OnClosed(func() {
			if !decided {
				decide("window-close")
			}
			finish()
			mygo.App.Quit()
		})
		w.Show()
	})
	if err := mygo.App.Run(); err != nil && !decided {
		r.Stop = "gui-setup"
	}
	if !decided {
		if r.Stop == "" {
			r.Stop = "window-close"
		}
		r.WallToDecisionMS = now()
		r.Relay = relay.snapshot()
	}
	finish()
	if native != nil {
		select {
		case <-native.Done:
			r.Cleanup = true
		case <-time.After(3 * time.Second):
		}
		r.Clocks.Close = snapshot().Close
	}
	return r
}
