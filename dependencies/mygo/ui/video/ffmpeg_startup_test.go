//go:build linux || (windows && (amd64 || arm64))

package video

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/internal/media"
	"github.com/egoist/mygo/ui"
)

func TestFFmpegHLSStartupWithDelayedTrack(t *testing.T) {
	decoder, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("FFmpeg is needed for the synthetic startup test")
	}
	probe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("FFprobe is needed for the synthetic startup test")
	}
	for _, test := range []struct {
		name, videoDelay, audioDelay string
	}{
		{"video-leads", "0", "0.25"},
		{"audio-leads", "0.25", "0"},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			// Keep the timing at 60 fps and the pixel count low for the race
			// detector. The separate transport fixture exercises 720p60.
			cmd := exec.CommandContext(ctx, decoder, "-v", "error", "-itsoffset", test.videoDelay,
				"-f", "lavfi", "-i", "color=white:s=320x180:r=60:d=1.25",
				"-itsoffset", test.audioDelay, "-f", "lavfi", "-i", `aevalsrc=0.36*sin(2*PI*880*t):s=48000:d=1.25`,
				"-c:v", "libx264", "-preset", "veryfast", "-threads:v", "2", "-g", "60", "-sc_threshold", "0",
				"-pix_fmt", "yuv420p", "-c:a", "aac", "-f", "hls", "-hls_segment_type", "fmp4",
				"-hls_time", "1", "-hls_playlist_type", "vod", "index.m3u8")
			cmd.Dir = dir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("generate startup HLS: %v (%s)", err, out)
			}
			server := httptest.NewServer(http.FileServer(http.Dir(dir)))
			defer server.Close()
			for _, nv12 := range []bool{false, true} {
				name := "BGRA"
				if nv12 {
					name = "NV12"
				}
				t.Run(name, func(t *testing.T) {
					for _, name := range []string{"joint", "split"} {
						t.Run(name, func(t *testing.T) {
							testFFmpegStartup(t, server.URL+"/index.m3u8", ffmpegTools{decoder: decoder, probe: probe, nv12: nv12, split: name == "split"})
						})
					}
				})
			}
		})
	}
}

func testFFmpegStartup(t *testing.T, input string, tools ffmpegTools) {
	t.Helper()
	var starts, closes atomic.Int32
	var stages atomic.Uint32
	firstPCM := "pipe-first-audio"
	if tools.split {
		firstPCM = "split-first-pcm"
	}
	tools.stats = new(FFmpegFixtureCounters)
	engine := newFFmpegEngine(t.Context(), input, tools, func(context.Context) (ffmpegAudio, error) {
		return &ffmpegTestAudio{starts: &starts, closes: &closes}, nil
	})
	engine.startup = func(s string) {
		t.Log(s)
		for i, stage := range []string{firstPCM, "pipe-first-video", "ui-first-picture", "presentation-handoff", "audio-clock-start"} {
			if strings.HasPrefix(s, "stage="+stage+" ") {
				stages.Or(1 << i)
			}
		}
	}
	p := ui.NewEngineVideoPlayer(engine)
	t.Cleanup(func() {
		p.Close()
		engine.mu.Lock()
		run := engine.run
		engine.mu.Unlock()
		if run != nil {
			select {
			case <-run.done:
			case <-time.After(5 * time.Second):
				t.Error("decoder did not exit after Close")
			}
		}
	})
	engine.PrepareStart(0)
	win := ui.NewTester(func(c *ui.Context) { ui.Video(c, p).Fill() }, 96, 64)
	waitForFFmpeg(t, func() bool {
		win.Frame()
		if err := p.Err(); err != nil {
			t.Fatal(err)
		}
		return p.Ready()
	})
	if _, confirmed := p.ConfirmedPosition(); confirmed || starts.Load() != 0 {
		t.Fatal("audio or the confirmed clock passed the first-picture gate")
	}
	engine.PresentStart() // Tester does not perform native presentation.
	waitForFFmpeg(t, func() bool {
		win.Frame()
		if err := p.Err(); err != nil {
			t.Fatal(err)
		}
		return starts.Load() > 0 && p.Position() > 300*time.Millisecond
	})
	if got := stages.Load(); got != 0b11111 {
		t.Fatalf("missing startup stages: %05b", got)
	}
	waitForFFmpeg(t, func() bool {
		win.Frame()
		if err := p.Err(); err != nil {
			t.Fatal(err)
		}
		return p.Ended()
	})
	if tools.split {
		peak := tools.stats.peakPCM.Load()
		if peak == 0 || peak > ffmpegPCMQueue+ffmpegSampleRate*ffmpegBlockAlign/50 {
			t.Fatalf("split PCM queue escaped its bound: peak=%d bytes", peak)
		}
		if submitted, read := tools.stats.AudioSubmittedFrames(), tools.stats.pcmRead.Load(); read == 0 || submitted != read {
			t.Fatalf("split audio lost frames: submitted=%d read=%d", submitted, read)
		}
	}
}

func TestFFmpegAudioUnderrunCountersAndRetainedPCM(t *testing.T) {
	for _, queued := range []bool{false, true} {
		name := "later-refill"
		if queued {
			name = "immediate-refill"
		}
		t.Run(name, func(t *testing.T) {
			stats := new(FFmpegFixtureCounters)
			sink := new(recordingFFmpegAudio)
			var diagnostics []string
			trace := &ffmpegStartup{start: time.Now(), log: func(line string) { diagnostics = append(diagnostics, line) }}
			s := ffmpegPlayback{openAudio: func() (ffmpegAudio, error) { return sink, nil },
				output: make(chan ffmpegPacket), hasAudio: true, first: true, stats: stats, startup: trace}
			run := &ffmpegRun{}
			engine := &ffmpegEngine{run: run, tools: ffmpegTools{stats: stats}, playing: true, taken: &ffmpegFrame{}, state: media.Ready}
			first := bytes.Repeat([]byte{1, 2, 3, 4}, 1920)
			second := bytes.Repeat([]byte{5, 6, 7, 8}, 1920)
			s.enqueue(ffmpegPacket{pcm: first})
			now := time.Now()
			_, state, err := s.advance(now, true, 1)
			if err != nil || state != media.Ready || !s.audioStarted {
				t.Fatalf("audio did not start: state=%v err=%v", state, err)
			}
			// Model a WASAPI poll that finds no frames pending and a clock
			// beyond the amount submitted, without a wall-clock wait.
			sink.played = 50 * time.Millisecond
			if queued {
				s.enqueue(ffmpegPacket{pcm: second})
			}
			_, state, err = s.advance(now, true, 1)
			wantState, wantBuffering := media.Buffering, int64(1)
			if queued {
				wantState, wantBuffering = media.Ready, 0
			}
			engine.publish(run, s.pos, state, nil, err)
			if err != nil || state != wantState || s.pos != 40*time.Millisecond || stats.underruns.Load() != 1 || stats.buffering.Load() != wantBuffering {
				t.Fatalf("state=%v pos=%v underruns=%d err=%v", state, s.pos, stats.underruns.Load(), err)
			}
			if !queued {
				s.enqueue(ffmpegPacket{pcm: second})
				if _, _, err := s.advance(now, true, 1); err != nil {
					t.Fatal(err)
				}
			}
			if !bytes.Equal(sink.pcm, append(first, second...)) || stats.underruns.Load() != 1 || !s.audioStarted {
				t.Fatal("refill lost or repeated PCM, or did not restart audio")
			}
			log := strings.Join(diagnostics, "\n")
			if strings.Count(log, "stage=audio-underrun") != 1 || strings.Count(log, "stage=audio-refill") != 1 || !strings.Contains(log, "sink_pending=0") {
				t.Fatalf("missing underrun or refill detail: %s", log)
			}
		})
	}
}

type recordingFFmpegAudio struct {
	manualFFmpegAudio
	pcm []byte
}

func (s *recordingFFmpegAudio) write(pcm []byte, _ float64) error {
	s.pcm = append(s.pcm, pcm...)
	return nil
}
