//go:build amd64 && mygo_mfgpudiag && !mygo_measure58 && !mygo_measure60

package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
)

func TestMFGPUControls(t *testing.T) {
	trial := os.Getenv("MYGO_MF_GPU_CONTROLS")
	switch trial {
	case "":
		t.Skip("set MYGO_MF_GPU_CONTROLS for the Windows generated-media fixture")
	case "baseline", "hold", "close":
	default:
		t.Fatal("expected baseline, hold, or close")
	}
	if os.Getenv("MYGO_FRAME_SERVER") != "" || os.Getenv("MYGO_FRAME_DELAY_MS") != "" || os.Getenv("MYGO_UNCAPPED") != "" {
		t.Fatal("run this fixture without playback overrides")
	}
	dir := t.TempDir()
	low := generateOwnedMFClip(t, dir, "320x180")
	high := generateOwnedMFClip(t, dir, "640x360")

	var armed, held, released atomic.Bool
	var holdNS atomic.Int64
	hold := func(stop <-chan struct{}) {
		if !armed.CompareAndSwap(true, false) {
			return
		}
		startedHold := time.Now()
		held.Store(true)
		defer func() {
			holdNS.Store(time.Since(startedHold).Nanoseconds())
			held.Store(false)
			released.Store(true)
		}()
		timer := time.NewTimer(200 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-stop:
		case <-timer.C:
		}
	}

	const (
		waitFirst = iota
		waitHold
		waitResize
		pause
		seek
		replace
		resume
		quit
	)
	stage := waitFirst
	var opened []*video.MFGPUFixture
	var current *video.MFGPUFixture
	var runErr error
	var resizeBefore float32
	var drawInHold, mainDispatchInHold int
	var heldFrame uint64
	var queued bool
	var p *playerWindow
	var seekTarget = 4 * time.Second
	b := &browser{playbackPath: filepath.Join(dir, "playback.json"), nativeVolume: 10, nativeDisplay: nativeDisplayPreferences{Danmaku: "show"}, nativeQuality: qualityHigh}
	route := screenRoute{}
	defer func() { mfGPUFixture = nil }()
	mfGPUFixture = func(b *browser, p *playerWindow, n *nativePlayer) {
		n.loadingStream, n.recorded = false, true
		n.stagedComments = &nativeCommentData{cues: makeDanmakuCues([]timedComment{
			{Body: "Generated comment A", VposMs: 100},
			{Body: "Generated comment B", VposMs: 1000},
			{Body: "Generated comment C", VposMs: 4200},
		})}
		path := high
		if n.quality == qualityEconomy {
			path = low
		}
		var stream *ui.VideoPlayer
		var err error
		if trial == "baseline" {
			stream, err = video.Open(path)
		} else {
			current, err = video.OpenMFGPUFixture(path, current, hold)
			if err == nil {
				opened = append(opened, current)
				stream = current.Player
			}
		}
		if err != nil {
			n.failStream("could not open generated MF fixture")
			runErr = err
			return
		}
		b.attachNativeStream(p, n, stream, "Owned MF generated fixture")
	}

	mygo.App.SetName("MyGo owned MF fixture")
	mygo.App.WhenReady(func() {
		p = &playerWindow{mode: nativePlayback}
		b.player = p
		queue := func(action func()) {
			queued = true
			go mygo.RunOnMain(func() {
				queued = false
				action()
			})
		}
		p.win = mygo.NewWindow(mygo.WindowOptions{Width: 960, Height: 660, Title: "Owned MF generated fixture",
			Content: ui.View(func(c *ui.Context) {
				if p.native == nil {
					return
				}
				b.drawPlayer(p, c)
				if held.Load() && current != nil {
					drawInHold++
					frame := current.Visible()
					if heldFrame == 0 {
						heldFrame = frame
					} else if frame != heldFrame {
						// One earlier reader copy can finish at the start of the hold.
						// It must settle, then remain stable for the remaining draws.
						heldFrame, drawInHold = frame, 1
					}
				}
				n := p.native
				s := n.stream
				if (runErr != nil || s == nil && !n.loadingStream) && !queued {
					if runErr == nil {
						runErr = errors.New("ordinary player rejected the generated video")
					}
					queue(p.win.Close)
					return
				}
				if queued || s == nil || !s.Ready() || s.Preparing() {
					return
				}
				position, confirmed := s.ConfirmedPosition()
				width, _ := c.Size()
				switch stage {
				case waitFirst:
					if !confirmed || position < 750*time.Millisecond {
						return
					}
					if w, h := s.Size(); w != 640 || h != 360 || n.quality != qualityHigh {
						runErr = errors.New("wrong first video size")
						return
					}
					resizeBefore = width
					if trial == "baseline" {
						stage = waitResize
						queue(func() { p.win.SetSize(760, 560) })
						return
					}
					if current.Visible() != 0 {
						stage = waitHold
						armed.Store(true)
					}
				case waitHold:
					if held.Load() && mainDispatchInHold == 0 {
						queue(func() {
							if !held.Load() {
								return
							}
							mainDispatchInHold++
							if trial == "close" {
								stage = quit
								p.win.Close()
							} else {
								p.win.SetSize(760, 560)
							}
						})
					}
					if released.Load() {
						stage = waitResize
						if mainDispatchInHold != 1 || trial == "hold" &&
							(heldFrame == 0 || drawInHold < 5 || time.Duration(holdNS.Load()) < 200*time.Millisecond) {
							runErr = errors.New("fixture missed UI dispatch, retained frame or moving comments during hold")
						}
						if trial == "close" {
							runErr = errors.New("window did not close before the held operation returned")
						}
					}
				case waitResize:
					if width < resizeBefore-50 {
						stage = pause
						queue(s.Pause)
					}
				case pause:
					if s.Paused() {
						stage = seek
						queue(func() { n.seek(seekTarget, "owned-fixture") })
					}
				case seek:
					if confirmed && position >= seekTarget-250*time.Millisecond && position <= seekTarget+250*time.Millisecond {
						stage = replace
						queue(func() { b.rememberNativeQuality(qualityEconomy); b.switchNativeQuality(p, n, qualityEconomy) })
					}
				case replace:
					w, h := s.Size()
					if w != 320 || h != 180 || n.quality != qualityEconomy || !s.Paused() || !confirmed ||
						position < seekTarget-250*time.Millisecond || position > seekTarget+250*time.Millisecond {
						return
					}
					if current != nil {
						select {
						case <-opened[0].Done():
						default:
							runErr = errors.New("replacement presented before the old owner drained")
							return
						}
					}
					stage = resume
					queue(s.Play)
				case resume:
					if confirmed && position >= seekTarget+500*time.Millisecond {
						stage = quit
						queue(p.win.Close)
					}
				}
			})})
		p.win.OnClosed(func() {
			p.stopNative()
			mygo.App.Quit()
		})
		b.loadNativePlayer(p, route)
	})
	watchdog := time.AfterFunc(55*time.Second, func() {
		mygo.RunOnMain(func() {
			runErr = errors.New("fixture did not finish its control sequence")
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
	for _, fixture := range opened {
		select {
		case <-fixture.Done():
			if err := fixture.CloseResult(); err != nil && runErr == nil {
				runErr = err
			}
		case <-time.After(5 * time.Second):
			t.Fatal("MF owner did not drain after the window closed")
		}
	}
	if appErr != nil || runErr != nil || stage != quit {
		t.Fatalf("fixture stopped at stage %d: app=%v fixture=%v", stage, appErr, runErr)
	}
	t.Logf("trial=%s completed; held draws=%d main dispatches during hold=%d hold=%s", trial, drawInHold, mainDispatchInHold, time.Duration(holdNS.Load()))
}

func generateOwnedMFClip(t *testing.T, dir, size string) string {
	t.Helper()
	path := filepath.Join(dir, strings.ReplaceAll(size, "x", "-")+".mp4")
	ctx, cancel := context.WithTimeout(t.Context(), 24*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-v", "error",
		"-f", "lavfi", "-i", "testsrc2=size="+size+":rate=30",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000",
		"-t", "12", "-c:v", "libx264", "-preset", "ultrafast", "-g", "30", "-pix_fmt", "yuv420p",
		"-c:a", "aac", path)
	if err := cmd.Run(); err != nil {
		t.Fatalf("generate local FFmpeg fixture: %v", err)
	}
	return path
}
