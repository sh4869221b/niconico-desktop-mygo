//go:build linux || (windows && (amd64 || arm64))

package video

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/internal/media"
)

const ffmpegTestBufferFrames = 1920 // 40 ms at 48 kHz

func TestFFmpegPacketIntakeRecoversReadyPCM(t *testing.T) {
	for _, test := range []struct {
		name  string
		extra int
	}{{"PCM-already-at-head", 0}, {"video-ahead-of-PCM", 2 * ffmpegFrameQueue}} {
		t.Run(test.name, func(t *testing.T) {
			h := newFFmpegIntakeTest(t, true)
			first, second, third := taggedFFmpegPCM(1, ffmpegTestBufferFrames), taggedFFmpegPCM(2, ffmpegTestBufferFrames), taggedFFmpegPCM(3, ffmpegTestBufferFrames)
			h.startPicture(t)
			h.send(t, ffmpegPacket{pcm: first})
			h.expectPCM(t, first)
			h.fillFuturePictures(t)
			if test.extra == 0 {
				// The send completes only after the fourth future frame was
				// accepted. The PCM is in the channel when WASAPI runs dry.
				h.send(t, ffmpegPacket{pcm: second})
				h.consumeBuffer()
			} else {
				h.send(t, ffmpegPacket{frame: &ffmpegFrame{at: 140 * time.Millisecond}})
				h.consumeBuffer()
				for i := 1; i < test.extra; i++ {
					h.send(t, ffmpegPacket{frame: &ffmpegFrame{at: time.Duration(140+20*i) * time.Millisecond}})
				}
				h.send(t, ffmpegPacket{pcm: second})
			}
			h.expectPCM(t, second)
			line := h.waitStage(t, "queue-recovery-packet")
			head := "pcm"
			if test.extra != 0 {
				head = "video"
			}
			if !strings.Contains(line, "head="+head+" ") || !strings.Contains(line, "next_video_in=20ms") {
				t.Fatalf("unexpected intake evidence: %s", line)
			}
			h.send(t, ffmpegPacket{pcm: third})
			h.consumeBuffer()
			h.expectPCM(t, third)
			waitForFFmpeg(t, func() bool {
				pic, _, ok := h.engine.Frame(time.Now())
				return ok && pic.W == 80 // the last due frame, not an overflow picture
			})
			if got := h.engine.tools.stats.interleaveSkipped.Load(); got != int64(test.extra) {
				t.Fatalf("discarded %d overflow pictures, expected %d", got, test.extra)
			}
		})
	}
}

func TestFFmpegPacketIntakeAudioLeadingPaused(t *testing.T) {
	h := newFFmpegIntakeTest(t, false)
	// 280 ms of PCM before the first picture crosses the normal high-water mark.
	h.send(t, ffmpegPacket{pcm: taggedFFmpegPCM(1, 7*ffmpegTestBufferFrames)})
	h.send(t, ffmpegPacket{pcm: taggedFFmpegPCM(2, ffmpegTestBufferFrames)})
	h.startPicture(t)
	if pos, confirmed := h.engine.ConfirmedPosition(); !confirmed || pos != 0 || len(h.sink.started) != 0 {
		t.Fatal("audio ran before the first picture or during pause")
	}
	h.engine.Play()
	for range 7 {
		h.expectPCM(t, taggedFFmpegPCM(1, ffmpegTestBufferFrames))
		h.consumeBuffer()
	}
	h.expectPCM(t, taggedFFmpegPCM(2, ffmpegTestBufferFrames))
}

func TestFFmpegPacketIntakeLimitsAndCancellation(t *testing.T) {
	t.Run("missing-PCM-cancel", func(t *testing.T) {
		h := newFFmpegIntakeTest(t, true)
		h.startPicture(t)
		first := taggedFFmpegPCM(1, ffmpegTestBufferFrames)
		h.send(t, ffmpegPacket{pcm: first})
		h.expectPCM(t, first)
		h.fillFuturePictures(t)
		h.consumeBuffer()
		h.waitStage(t, "queue-wait-audio")
		h.stop(t)
		if h.sink.closes.Load() != 1 || len(h.sink.writes) != 0 {
			t.Fatal("cancel did not release the endpoint cleanly")
		}
	})
	t.Run("video-tail-without-more-PCM", func(t *testing.T) {
		h := newFFmpegIntakeTest(t, true)
		h.startPicture(t)
		first := taggedFFmpegPCM(1, ffmpegTestBufferFrames)
		h.send(t, ffmpegPacket{pcm: first})
		h.expectPCM(t, first)
		h.fillFuturePictures(t)
		h.consumeBuffer()
		const extra = 2 * ffmpegFrameQueue
		for i := range extra {
			ms := 140 + 20*i
			h.send(t, ffmpegPacket{frame: &ffmpegFrame{at: time.Duration(ms) * time.Millisecond, picture: media.Picture{W: ms, H: 1}}})
		}
		close(h.packets)
		waitForFFmpeg(t, func() bool {
			state, err := h.engine.State()
			if err != nil {
				t.Fatal(err)
			}
			return state == media.Ended
		})
		pic, _, ok := h.engine.Frame(time.Now())
		want := (140 + 20*(extra-1))
		if !ok || pic.W != want || h.engine.Position() != time.Duration(want+20)*time.Millisecond ||
			h.engine.tools.stats.interleaveSkipped.Load() != extra || len(h.sink.writes) != 0 {
			t.Fatal("video tail did not end on its last frame with bounded picture retention")
		}
	})
	t.Run("too-much-audio-before-picture", func(t *testing.T) {
		h := newFFmpegIntakeTest(t, true)
		h.send(t, ffmpegPacket{pcm: taggedFFmpegPCM(1, ffmpegPCMMaxPacket/ffmpegBlockAlign)})
		h.send(t, ffmpegPacket{pcm: taggedFFmpegPCM(2, (ffmpegPCMMaxQueued-ffmpegPCMMaxPacket)/ffmpegBlockAlign)})
		h.send(t, ffmpegPacket{pcm: taggedFFmpegPCM(3, 1)})
		h.expectInterleaveError(t)
		if len(h.sink.writes) != 0 {
			t.Fatal("audio ran without a first picture")
		}
	})
}

func taggedFFmpegPCM(tag byte, frames int) []byte {
	return bytes.Repeat([]byte{tag, 1, tag, 2}, frames)
}

type ffmpegIntakeTest struct {
	engine  *ffmpegEngine
	packets chan ffmpegPacket
	sink    *ffmpegIntakeAudio
	wake    chan struct{}
	trace   chan string
	done    chan struct{}
	cancel  context.CancelFunc
}

func newFFmpegIntakeTest(t *testing.T, playing bool) *ffmpegIntakeTest {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	h := &ffmpegIntakeTest{packets: make(chan ffmpegPacket, 1), sink: &ffmpegIntakeAudio{writes: make(chan []byte, 32), started: make(chan struct{}, 16)},
		wake: make(chan struct{}, 1), trace: make(chan string, 32), done: make(chan struct{}), cancel: cancel}
	run := &ffmpegRun{cancel: cancel, done: h.done, control: make(chan struct{}, 1), startup: &ffmpegStartup{start: time.Now(), log: func(line string) {
		select {
		case h.trace <- line:
		default:
		}
	}}}
	h.engine = newFFmpegEngine(ctx, "", ffmpegTools{stats: new(FFmpegFixtureCounters)}, nil)
	h.engine.playing, h.engine.run = playing, run
	h.engine.SetWake(func() {
		select {
		case h.wake <- struct{}{}:
		default:
		}
	})
	go func() {
		defer close(h.done)
		s := &ffmpegPlayback{output: h.packets, interval: 20 * time.Millisecond, hasAudio: true, startup: run.startup, stats: h.engine.tools.stats,
			openAudio: func() (ffmpegAudio, error) { return h.sink, nil }}
		defer s.closeAudio()
		h.engine.playPackets(ctx, run, s, 0, 1, func() error { return nil })
	}()
	t.Cleanup(func() { h.stop(t) })
	return h
}

func (h *ffmpegIntakeTest) waitStage(t *testing.T, stage string) string {
	t.Helper()
	guard := time.NewTimer(5 * time.Second)
	defer guard.Stop()
	for {
		select {
		case line := <-h.trace:
			if strings.HasPrefix(line, "stage="+stage+" ") {
				return line
			}
		case <-guard.C:
			t.Fatalf("packet loop did not report %s", stage)
		}
	}
}

func (h *ffmpegIntakeTest) expectInterleaveError(t *testing.T) {
	t.Helper()
	select {
	case <-h.done:
		state, err := h.engine.State()
		if state != media.Failed || !errors.Is(err, errFFmpegInterleave) {
			t.Fatalf("expected explicit interleave failure, state=%v err=%v", state, err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("packet loop did not stop at the interleave limit")
	}
}

func (h *ffmpegIntakeTest) stop(t *testing.T) {
	t.Helper()
	h.cancel()
	select {
	case <-h.done:
	case <-time.After(5 * time.Second):
		t.Fatal("FFmpeg packet loop failed to cancel")
	}
}

func (h *ffmpegIntakeTest) send(t *testing.T, p ffmpegPacket) {
	t.Helper()
	select {
	case h.packets <- p:
	case <-h.done:
		_, err := h.engine.State()
		t.Fatalf("FFmpeg packet loop closed: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("FFmpeg packet loop stopped accepting packets")
	}
}

func (h *ffmpegIntakeTest) startPicture(t *testing.T) {
	t.Helper()
	h.send(t, ffmpegPacket{frame: &ffmpegFrame{picture: media.Picture{W: 1, H: 1}}})
	waitForFFmpeg(t, func() bool {
		_, _, ok := h.engine.Frame(time.Now())
		return ok
	})
}

func (h *ffmpegIntakeTest) fillFuturePictures(t *testing.T) {
	t.Helper()
	for i := range ffmpegFrameQueue {
		ms := 60 + 20*i
		h.send(t, ffmpegPacket{frame: &ffmpegFrame{at: time.Duration(ms) * time.Millisecond, picture: media.Picture{W: ms, H: 1}}})
	}
}

func (h *ffmpegIntakeTest) expectPCM(t *testing.T, want []byte) {
	t.Helper()
	select {
	case got := <-h.sink.writes:
		if !bytes.Equal(got, want) {
			t.Fatalf("PCM was changed, repeated or reordered: got %d bytes, want %d", len(got), len(want))
		}
	case <-time.After(5 * time.Second):
		state, err := h.engine.State()
		var diagnostics []string
		for len(h.trace) > 0 {
			diagnostics = append(diagnostics, <-h.trace)
		}
		t.Fatalf("PCM never reached the sink: state=%v pos=%v packets_waiting=%d err=%v\n%s", state, h.engine.Position(), len(h.packets), err, strings.Join(diagnostics, "\n"))
	}
}

func (h *ffmpegIntakeTest) consumeBuffer() {
	h.sink.played.Add(int64(40 * time.Millisecond))
	h.engine.Play() // wakes the select to read the simulated endpoint clock
}

type ffmpegIntakeAudio struct {
	played    atomic.Int64
	submitted int64
	writes    chan []byte
	started   chan struct{}
	closes    atomic.Int32
}

func (s *ffmpegIntakeAudio) start() error { s.started <- struct{}{}; return nil }
func (*ffmpegIntakeAudio) stop() error    { return nil }
func (s *ffmpegIntakeAudio) reset() error { s.played.Store(0); s.submitted = 0; return nil }
func (s *ffmpegIntakeAudio) status() (int, int, time.Duration, error) {
	played := time.Duration(s.played.Load())
	pending := int(max(0, s.submitted-int64(played)*ffmpegSampleRate/int64(time.Second)))
	return ffmpegTestBufferFrames - pending, pending, played, nil
}
func (s *ffmpegIntakeAudio) write(pcm []byte, _ float64) error {
	s.submitted += int64(len(pcm) / ffmpegBlockAlign)
	s.writes <- bytes.Clone(pcm)
	return nil
}
func (s *ffmpegIntakeAudio) close() { s.closes.Add(1) }
