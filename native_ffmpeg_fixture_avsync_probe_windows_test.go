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
	"slices"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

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
			case len(audio.tones) < 240 && !audio.summary && scanFixtureTone(line, &stamp):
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
	if !fixtureAVMode(mode) {
		return nil
	}
	if os.Getenv("MYGO_FFMPEG_FIXTURE_PIXELS") != "nv12" {
		t.Fatal("A/V unverified: the Present marker requires the fixture's NV12 transport")
	}
	if ui.FixtureVideoQPC() <= 0 {
		t.Fatal("A/V unverified: QueryPerformanceCounter unavailable")
	}
	var audio *fixtureAudio
	if mode == "avsync" {
		if set == "silent" || os.Getenv("MYGO_FFMPEG_FIXTURE_AUDIO_CLOCK") != "" {
			t.Fatal("A/V unverified: need tones and the real WASAPI endpoint")
		}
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
				return fmt.Errorf("A/V unverified: process capture did not complete: %v", err)
			}
			return nil
		case <-time.After(3 * time.Second):
			audio.cancel()
			<-audio.done
			return errors.New("A/V unverified: process audio probe did not exit")
		}
	}

	var mu sync.Mutex
	// 180 s at 60 decoded pictures per second takes at most 10,800
	// entries. Also tolerate an extra generation without growing the log.
	presents := make([]avPresent, 0, 12_000)
	var seekStamp int64
	var overflow bool
	watch := func(at time.Duration, image, version uint64, flash bool, before, after int64) {
		mu.Lock()
		defer mu.Unlock()
		if n := len(presents); n > 0 && presents[n-1].image == image && presents[n-1].version == version {
			return
		}
		if len(presents) == cap(presents) {
			overflow = true
			return
		}
		presents = append(presents, avPresent{image: image, version: version, at: at, flash: flash, before: before, after: after})
	}
	return &fixtureAVSession{
		arm:  func() { ui.ObserveFixtureVideoPresent(watch) },
		seek: func() { seekStamp = ui.FixtureVideoQPC() },
		stop: func() {
			if err := stopAudio(); err != nil {
				t.Error(err)
			}
		},
		report: func() error {
			if err := stopAudio(); err != nil {
				return err
			}
			mu.Lock()
			frames := slices.Clone(presents)
			bad := overflow
			mu.Unlock()
			if bad {
				return errors.New("A/V unverified: Present observation limit reached")
			}
			var tones []int64
			if audio == nil {
				t.Log("av-sync status=unverified reason=no-real-process-loopback")
			} else {
				t.Log("stage=process-audio-probe-reaped")
				t.Logf("av-process-audio packets=%d timestamp_invalid=%d discontinuities=%d tones=%d",
					audio.packets, audio.invalid, audio.gaps, len(audio.tones))
				tones = audio.tones
			}
			expected := 0.0
			if set == "offset" || set == "long-offset" {
				expected = 250
			}
			return reportFixturePresents(t, frames, tones, audio != nil, expected, seekStamp, fixtureLongSet(set))
		},
	}
}
