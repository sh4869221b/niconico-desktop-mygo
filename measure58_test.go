//go:build mygo_measure58 && windows

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
)

// TestMain owns the OS main thread locked by MyGo's initialization. Go test
// executes individual tests on worker goroutines, which cannot run App.Run.
var measure58Run = make(chan chan error)

func TestMain(m *testing.M) {
	finished := make(chan int, 1)
	go func() { finished <- m.Run() }()
	select {
	case result := <-measure58Run:
		result <- mygo.App.Run()
		os.Exit(<-finished)
	case code := <-finished:
		os.Exit(code)
	}
}

var seek58Log *json.Encoder

func traceSeek58(target time.Duration, source string) {
	if seek58Log != nil {
		_ = seek58Log.Encode(map[string]any{"event": "seek", "utc_ns": time.Now().UnixNano(), "target_ns": target.Nanoseconds(), "source": source})
	}
}

func traceNativeFailure58(message string) {
	if seek58Log != nil {
		_ = seek58Log.Encode(map[string]any{"event": "native-stream-failure", "utc_ns": time.Now().UnixNano(), "message": message})
	}
}

// This opt-in interactive test opens the production native player view. It
// records observations; closing the window does not assert that #58 is fixed.
func TestMeasure58(t *testing.T) {
	u, err := url.Parse(os.Getenv("MYGO_HLS_URL"))
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.User != nil {
		t.Fatal("set MYGO_HLS_URL to the loopback fixture")
	}
	followup := os.Getenv("MYGO_HLS_FOLLOWUP")
	if followup != "" && followup != "play" && followup != "seek" {
		t.Fatal("MYGO_HLS_FOLLOWUP must be unset, play, or seek")
	}
	pointerMode := os.Getenv("MYGO_HLS_POINTER")
	if pointerMode != "" && pointerMode != "drag" && pointerMode != "click" {
		t.Fatal("MYGO_HLS_POINTER must be unset, drag, or click")
	}
	if pointerMode == "drag" && followup != "" {
		t.Fatal("run pointer drag without MYGO_HLS_FOLLOWUP")
	}
	periodicPoll := os.Getenv("MYGO_HLS_PERIODIC_POLL") != "0"
	wakeMode := os.Getenv("MYGO_HLS_WAKE")
	switch wakeMode {
	case "":
	case "f9", "redraw", "idle", "retry":
		if pointerMode != "drag" || periodicPoll || os.Getenv("MYGO_HLS_SUPPRESS_PAUSED_STEP") == "1" {
			t.Fatal("a wake trial needs pointer drag, periodic polling disabled, and ordinary FrameStep")
		}
	case "resume":
		if pointerMode != "" || followup != "" || periodicPoll {
			t.Fatal("a resume trial needs pointer and follow-up unset and periodic polling disabled")
		}
	default:
		t.Fatal("MYGO_HLS_WAKE must be unset, f9, redraw, idle, retry, or resume")
	}
	f, err := os.OpenFile(os.Getenv("MYGO_HLS_TRACE"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	seek58Log = json.NewEncoder(f)
	defer func() { seek58Log = nil }()
	suppressPausedStep := os.Getenv("MYGO_HLS_SUPPRESS_PAUSED_STEP") == "1"
	_ = seek58Log.Encode(map[string]any{"event": "config", "utc_ns": time.Now().UnixNano(), "go_version": runtime.Version(),
		"suppress_paused_step": suppressPausedStep, "periodic_poll": periodicPoll, "followup": followup, "pointer": pointerMode, "wake": wakeMode})
	mygo.App.SetName("MyGo Issue 58 measurement")
	var openErr error
	mygo.App.WhenReady(func() {
		video.SetMeasure58SuppressPausedStep(suppressPausedStep)
		video.SetMeasure58DisablePausedSeekWake(wakeMode == "f9" || wakeMode == "redraw" || wakeMode == "idle")
		s, err := video.OpenURL(u.String())
		if err != nil {
			openErr = err
			mygo.App.Quit()
			return
		}
		s.SetVolume(0)
		s.PrepareStart(0)
		ctx, cancel := context.WithCancel(context.Background())
		n := &nativePlayer{stream: s, cancel: cancel, recorded: true}
		p := &playerWindow{native: n}
		b := &browser{player: p}
		var last string
		var startupReported bool
		var trial int
		var inTrial bool
		var scripted, stepAccepted, pointerActive bool
		var pendingFollowup string
		const firstTarget, nextTarget = 566 * time.Second, 530 * time.Second
		const windowTitle = "Issue 58 / local HLS"
		mark := func(event string) {
			_ = seek58Log.Encode(map[string]any{
				"event": event, "utc_ns": time.Now().UnixNano(), "trial": trial,
				"paused": s.Paused(), "ready": s.Ready() && !s.Preparing(),
			})
		}
		wake := wakeMeasurement58{mode: wakeMode, stream: s, mark: mark}
		onPointer := func(event *seekPointerEvent58, at time.Time, reason string) {
			fields := map[string]any{"utc_ns": at.UnixNano(), "trial": trial, "paused": s.Paused()}
			if event == nil {
				fields["event"], fields["reason"] = "pointer-abort", reason
				stepAccepted, pointerActive, pendingFollowup = false, false, ""
				wake.stop()
			} else {
				fields["event"], fields["kind"] = "pointer", event.kind
				fields["planned_ns"], fields["target_ns"] = event.after.Nanoseconds(), event.position.Nanoseconds()
				if event.kind == "up" {
					pointerActive = false
					wake.release(at)
					p.win.SetTitle(windowTitle + " / pointer released / F9 end")
				}
			}
			_ = seek58Log.Encode(fields)
		}
		p.win = mygo.NewWindow(mygo.WindowOptions{Title: windowTitle + " / F8 start, F7 input, F9 end", Width: 1000, Height: 700, Content: ui.View(func() {
			c := ui.Current()
			// TODO(mygo 1.0): c.Shortcut is gone: use ui.Shortcut(mods, key, func() { … })
			if c.Shortcut(0, ui.KeyF8) && !c.ShortcutRepeated() && !inTrial {
				trial++
				inTrial = true
				scripted, stepAccepted = false, false
				pendingFollowup = followup
				mark("trial-start")
				video.SetMeasure58Trace(func(event map[string]any) {
					if _, stamped := event["utc_ns"]; !stamped {
						event["utc_ns"] = time.Now().UnixNano()
					}
					_ = seek58Log.Encode(event)
					if scripted && pendingFollowup != "" && event["event"] == "mf-frame" && event["step_hresult"] == uint32(0) {
						stepAccepted = true
					}
				})
				p.win.SetTitle(fmt.Sprintf("%s / trial %d recording / F9 end", windowTitle, trial))
			}
			f9 := c.Shortcut(0, ui.KeyF9) && !c.ShortcutRepeated() && inTrial && !pointerActive
			ending := f9 && (wakeMode == "" || wakeMode == "f9" || wakeMode == "resume")
			startInput := c.Shortcut(0, ui.KeyF7) && !c.ShortcutRepeated() && inTrial && !ending && !scripted &&
				wakeMode != "resume" &&
				(s.Paused() || pointerMode == "drag" || pointerMode == "click" && followup == "") &&
				(wakeMode == "" || s.Paused()) &&
				s.Ready() && !s.Preparing() && s.Duration() > firstTarget
			if startInput && pointerMode == "" {
				scripted = true
				mark("fixed-seek-start")
				n.seek(firstTarget, "fixture")
			}
			measure58Track = seekTrack58{}
			measuringWake := inTrial && !wake.released.IsZero()
			if measuringWake {
				if f9 {
					mark("wake-f9-before-view")
				}
				mark("wake-view-start")
			}
			b.drawPlayer(p)
			if measuringWake {
				mark("wake-view-end")
				if f9 {
					mark("wake-f9-after-view")
				}
			}
			if startInput && pointerMode != "" {
				start, confirmed := s.ConfirmedPosition()
				if confirmed && start < firstTarget {
					scripted, pointerActive = true, true
					if pointerMode == "click" {
						mark("fixed-seek-start")
					}
					replaySeekPointer58(ctx, p.win, pointerMode, start, firstTarget, s.Duration(), onPointer)
				}
			}
			if stepAccepted && !pointerActive {
				// Issue the follow-up after the view has returned from FrameStep.
				// The callback can already have arrived; the trace checks this.
				stepAccepted = false
				command := pendingFollowup
				pendingFollowup = ""
				if !ending && s.Paused() {
					switch command {
					case "play":
						mark("fixed-followup-play")
						n.togglePlayback()
					case "seek":
						mark("fixed-followup-seek")
						n.seek(nextTarget, "fixture")
					}
				}
			}
			if !startupReported && (n.status != "" || s.Ready() && !s.Preparing()) {
				// TODO(mygo 1.0): c.WindowVisibleTime is not in 1.0's *ui.Context
				visible, _ := c.WindowVisibleTime()
				_ = seek58Log.Encode(map[string]any{"event": "startup-result", "utc_ns": time.Now().UnixNano(),
					"window_visible_ns": visible.Nanoseconds(), "ready": s.Ready(), "preparing": s.Preparing(),
					"failure": n.status})
				startupReported = true
			}
			state := map[string]any{"event": "sample", "position_ns": s.Position().Nanoseconds(), "ready": s.Ready(), "preparing": s.Preparing(), "buffering": s.Buffering(), "playing": s.Playing(), "paused": s.Paused(), "failure": n.status}
			if position, confirmed := s.ConfirmedPosition(); confirmed {
				state["confirmed_position_ns"] = position.Nanoseconds()
			}
			encoded, _ := json.Marshal(state)
			if string(encoded) != last {
				last = string(encoded)
				state["utc_ns"] = time.Now().UnixNano()
				_ = seek58Log.Encode(state)
			}
			if ending {
				video.SetMeasure58Trace(nil)
				mark("trial-end")
				inTrial = false
				wake.stop()
				p.win.SetTitle(fmt.Sprintf("%s / trial %d recorded / F8 start", windowTitle, trial))
			}
			if periodicPoll {
				// TODO(mygo 1.0): c.After(d) asked for a frame later; c.After(d, fn) runs fn then (returning a cancel func): change state in fn
				c.After(50 * time.Millisecond)
			}
		})})
		wake.win = p.win
		p.win.OnBlur(p.cancelNativeScrub)
		p.win.OnClosed(func() {
			video.SetMeasure58Trace(nil)
			if inTrial {
				if wakeMode != "f9" && !wake.released.IsZero() && time.Since(wake.released) >= wakeObserveFor58 {
					mark("trial-end")
				} else {
					mark("trial-interrupted")
				}
			}
			wake.stop()
			cancel()
			s.Close()
			mygo.App.Quit()
		})
	})
	result := make(chan error)
	measure58Run <- result
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if openErr != nil {
		t.Fatal(openErr)
	}
}
