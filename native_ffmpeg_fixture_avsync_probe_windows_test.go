//go:build mygo_measure58 && mygo_avsync_fixture && (amd64 || arm64)

package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/egoist/mygo/ui"
)

var (
	fixtureCounter   = syscall.NewLazyDLL("kernel32.dll").NewProc("QueryPerformanceCounter")
	fixtureFrequency = syscall.NewLazyDLL("kernel32.dll").NewProc("QueryPerformanceFrequency")
)

type fixtureFlash struct {
	qpc          int64
	at, readback time.Duration
}

type fixtureAudio struct {
	cancel                 context.CancelFunc
	stop                   func()
	done                   chan error
	tones                  []int64
	packets, invalid, gaps int
	summary                bool
}

func startFixtureAudio(t *testing.T) *fixtureAudio {
	t.Helper()
	executable := os.Getenv("MYGO_FFMPEG_FIXTURE_AUDIO_PROBE")
	if !filepath.IsAbs(executable) || filepath.Base(executable) != "mygo-process-tone.exe" {
		t.Fatal("set MYGO_FFMPEG_FIXTURE_AUDIO_PROBE to the absolute path of mygo-process-tone.exe")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cmd := exec.CommandContext(ctx, executable, strconv.Itoa(os.Getpid()))
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	audio := &fixtureAudio{cancel: cancel, stop: func() {
		_, _ = in.Write([]byte{1})
		_ = in.Close()
	}, done: make(chan error, 1)}
	ready := make(chan struct{})
	go func() {
		var parseErr error
		var started bool
		s := bufio.NewScanner(out)
		for s.Scan() {
			var stamp int64
			switch line := s.Text(); {
			case !started && line == "READY":
				started = true
				close(ready)
			case len(audio.tones) < 128 && !audio.summary && scanFixtureTone(line, &stamp):
				audio.tones = append(audio.tones, stamp)
			case !audio.summary && scanFixtureAudioSummary(line, audio):
				audio.summary = true
			default:
				parseErr = errors.New("unexpected process audio probe response")
			}
		}
		audio.done <- errors.Join(parseErr, s.Err(), cmd.Wait())
	}()
	select {
	case <-ready:
		return audio
	case err := <-audio.done:
		cancel()
		t.Fatalf("process audio probe could not start: %v %s", err, stderr.String())
	case <-time.After(6 * time.Second):
		cancel()
		<-audio.done
		t.Fatal("process audio probe did not become ready")
	}
	return nil
}

func scanFixtureTone(line string, stamp *int64) bool {
	_, err := fmt.Sscanf(line, "TONE %d", stamp)
	return err == nil && *stamp > 0
}

func scanFixtureAudioSummary(line string, a *fixtureAudio) bool {
	_, err := fmt.Sscanf(line, "DONE %d %d %d", &a.packets, &a.invalid, &a.gaps)
	return err == nil
}

func openFixtureAV(t *testing.T, mode, set string) *fixtureAVSession {
	t.Helper()
	if mode != "avsync" && mode != "avsync-video" {
		return nil
	}
	if (set == "silent") != (mode == "avsync-video") {
		t.Fatal("avsync uses audio fixtures; avsync-video uses the silent fixture")
	}
	var frequency int64
	if ok, _, err := fixtureFrequency.Call(uintptr(unsafe.Pointer(&frequency))); ok == 0 || frequency <= 0 {
		t.Fatalf("QueryPerformanceFrequency: %v", err)
	}
	clock := func() int64 {
		var count int64
		if ok, _, _ := fixtureCounter.Call(uintptr(unsafe.Pointer(&count))); ok == 0 {
			return 0
		}
		return count/frequency*10_000_000 + count%frequency*10_000_000/frequency
	}
	var audio *fixtureAudio
	if mode == "avsync" {
		audio = startFixtureAudio(t)
	}
	var captureFinished bool
	stopAudio := func() error {
		if audio == nil || captureFinished {
			return nil
		}
		captureFinished = true
		defer audio.cancel()
		audio.stop()
		select {
		case err := <-audio.done:
			if err != nil || !audio.summary {
				return fmt.Errorf("process capture did not complete: %v", err)
			}
			return nil
		case <-time.After(3 * time.Second):
			audio.cancel()
			<-audio.done
			return errors.New("process audio probe did not exit")
		}
	}
	var flashes []fixtureFlash
	var seekStamp int64
	var requested time.Duration
	watch := func(at, cost time.Duration) {
		if at >= requested && len(flashes) < 64 {
			flashes = append(flashes, fixtureFlash{clock(), at, cost})
		}
	}
	return &fixtureAVSession{
		arm: func() { ui.SetFixtureAVObserver(watch) },
		seek: func(at time.Duration) {
			seekStamp, requested = clock(), at
			ui.SetFixtureAVObserver(watch)
		},
		stop: func() {
			if err := stopAudio(); err != nil {
				t.Error(err)
			}
		},
		report: func() error {
			for _, f := range flashes {
				t.Logf("av-frame-submit qpc_100ns=%d media_ms=%.3f readback_ms=%.3f post_seek=%t",
					f.qpc, milliseconds(f.at), milliseconds(f.readback), seekStamp > 0 && f.qpc >= seekStamp)
			}
			var tones []int64
			if audio != nil {
				if err := stopAudio(); err != nil {
					return err
				}
				t.Log("stage=process-audio-probe-reaped")
				t.Logf("av-process-audio packets=%d timestamp_invalid=%d discontinuities=%d tones=%d",
					audio.packets, audio.invalid, audio.gaps, len(audio.tones))
				for _, qpc := range audio.tones {
					postSeek := seekStamp > 0 && qpc >= seekStamp
					t.Logf("av-tone-onset qpc_100ns=%d post_seek=%t", qpc, postSeek)
					if seekStamp == 0 || postSeek {
						tones = append(tones, qpc)
					}
				}
			}
			var candidates []avTimeMark
			for _, f := range flashes {
				if f.qpc == 0 {
					return errors.New("QueryPerformanceCounter failed for a frame")
				}
				if seekStamp == 0 || f.qpc >= seekStamp {
					candidates = append(candidates, avTimeMark{qpc: f.qpc, mediaMS: milliseconds(f.at)})
				}
			}
			if len(candidates) < 2 {
				return errors.New("insufficient observed white frames")
			}
			if audio == nil {
				return nil
			}
			if audio.invalid != 0 {
				t.Log("av capture includes invalid timestamps; those packets were discarded")
			}
			expected := 0.0
			if set == "offset" {
				expected = 250
			}
			pairs := pairFixtureAV(candidates, tones, expected)
			for _, p := range pairs {
				t.Logf("av-pair media_ms=%.3f tone_minus_submit_ms=%.3f expected_ms=%.0f residual_ms=%.3f",
					p.mediaMS, p.deltaMS, expected, p.deltaMS-expected)
			}
			t.Logf("av-pair-summary pairs=%d unpaired_frames=%d unpaired_tones=%d", len(pairs), len(candidates)-len(pairs), len(tones)-len(pairs))
			if len(pairs) < 2 {
				return errors.New("A/V unverified: too few unambiguous process-tone pairs")
			}
			return nil
		},
	}
}

func milliseconds(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }
