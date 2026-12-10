//go:build linux || (windows && (amd64 || arm64))

package video

import (
	"context"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/internal/media"
	"github.com/egoist/mygo/ui"
)

// The portable test uses a real FFmpeg process and HLS fixture. This sink
// simulates the endpoint clock so the display and lifecycle can run on Linux.
type ffmpegTestAudio struct {
	playingSince time.Time
	played       time.Duration
	submitted    int64
	starts       *atomic.Int32
	closes       *atomic.Int32
}

func (s *ffmpegTestAudio) start() error {
	s.playingSince = time.Now()
	s.starts.Add(1)
	return nil
}
func (s *ffmpegTestAudio) stop() error {
	_, _, s.played, _ = s.status()
	s.playingSince = time.Time{}
	return nil
}
func (s *ffmpegTestAudio) reset() error {
	s.played, s.submitted = 0, 0
	return nil
}
func (s *ffmpegTestAudio) status() (int, int, time.Duration, error) {
	played := s.played
	if !s.playingSince.IsZero() {
		played += time.Since(s.playingSince)
	}
	pending := int(max(0, s.submitted-int64(played)*ffmpegSampleRate/int64(time.Second)))
	return max(0, 1920-pending), pending, played, nil
}
func (s *ffmpegTestAudio) write(pcm []byte, _ float64) error {
	s.submitted += int64(len(pcm) / ffmpegBlockAlign)
	return nil
}
func (s *ffmpegTestAudio) close() { s.closes.Add(1) }

func TestFFmpegHLSFirstPictureLatestSeekAndRelease(t *testing.T) {
	t.Run("BGRA", func(t *testing.T) { testFFmpegHLSSeekAndRelease(t, false, false) })
	t.Run("NV12", func(t *testing.T) { testFFmpegHLSSeekAndRelease(t, true, false) })
	t.Run("SplitNV12", func(t *testing.T) { testFFmpegHLSSeekAndRelease(t, true, true) })
}

func testFFmpegHLSSeekAndRelease(t *testing.T, nv12, split bool) {
	decoder, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is needed for the synthetic HLS test")
	}
	probe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("ffprobe is needed for the synthetic HLS test")
	}

	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, decoder, "-v", "error", "-f", "lavfi", "-i",
		"color=red:size=96x64:rate=25:duration=2", "-f", "lavfi", "-i", "color=blue:size=96x64:rate=25:duration=2",
		"-f", "lavfi", "-i", `aevalsrc=0.3*sin(2*PI*if(lt(t\,2)\,440\,880)*t):s=48000:d=4`,
		"-filter_complex", "[0:v][1:v]concat=n=2:v=1:a=0[v]", "-map", "[v]", "-map", "2:a",
		"-c:v", "libx264", "-threads:v", "1", "-g", "25", "-sc_threshold", "0", "-c:a", "aac",
		"-f", "hls", "-hls_segment_type", "fmp4", "-hls_time", "1", "-hls_playlist_type", "vod",
		"-var_stream_map", "v:0,agroup:sound a:0,agroup:sound,default:yes", "-master_pl_name", "index.m3u8",
		"-hls_segment_filename", "part%v_%d.m4s", "variant%v.m3u8")
	cmd.Dir = dir // Relative filenames in the playlist are portable across OSes.
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate HLS: %v (%s)", err, output)
	}

	release := make(chan struct{})
	var unblock sync.Once
	var block atomic.Bool
	files := http.FileServer(http.Dir(dir))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if block.Load() {
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		files.ServeHTTP(w, r)
	}))
	defer func() {
		unblock.Do(func() { close(release) })
		server.Close()
	}()
	var starts, closes atomic.Int32
	firstPCM := make(chan []byte, 4)
	engine := newFFmpegEngine(t.Context(), server.URL+"/index.m3u8", ffmpegTools{decoder: decoder, probe: probe, nv12: nv12, split: split}, func(context.Context) (ffmpegAudio, error) {
		return &ffmpegSeekTestAudio{ffmpegTestAudio: ffmpegTestAudio{starts: &starts, closes: &closes}, first: firstPCM}, nil
	})
	p := ui.NewEngineVideoPlayer(engine)
	defer p.Close()
	defer func() {
		if t.Failed() {
			engine.mu.Lock()
			defer engine.mu.Unlock()
			t.Logf("state=%d playing=%t preparing=%t picture taken=%t position=%v duration=%v audio starts=%d closes=%d", engine.state, engine.playing, engine.preparing, engine.taken != nil, engine.position, engine.info.duration, starts.Load(), closes.Load())
		}
	}()
	// Tester rasterizes the UI but does not acknowledge presentation to a
	// StartPreparer. Drive that acknowledgement explicitly below.
	engine.PrepareStart(300 * time.Millisecond)
	win := ui.NewTester(func(c *ui.Context) { ui.Video(c, p).Fill().Background(ui.RGB(0, 0, 0)) }, 96, 64)

	pixelMatches := func(red bool) bool {
		pixel := win.Image().RGBAAt(48, 32)
		if red {
			return pixel.R > 230 && pixel.B < 10
		}
		return pixel.B > 230 && pixel.R < 10
	}
	waitForFFmpeg(t, func() bool {
		win.Frame()
		if err := p.Err(); err != nil {
			t.Fatal(err)
		}
		return p.Ready() && pixelMatches(true)
	})
	if _, confirmed := p.ConfirmedPosition(); confirmed || starts.Load() != 0 || p.Duration() < 3*time.Second {
		t.Fatalf("initial picture was not held silently, start=%d duration=%v", starts.Load(), p.Duration())
	}

	engine.PresentStart()
	waitForFFmpeg(t, func() bool {
		win.Frame()
		if state, err := engine.State(); state == media.Failed {
			t.Fatalf("playback failed: %v", err)
		}
		return starts.Load() > 0 && p.Position() >= 400*time.Millisecond
	})
	if got := ffmpegFirstToneCrossings(t, firstPCM); got < 12 || got > 23 {
		t.Fatalf("expected initial 440 Hz PCM, got %d crossings in 20 ms", got)
	}
	p.Pause()
	engine.mu.Lock()
	previousRun := engine.run
	engine.mu.Unlock()

	block.Store(true)
	p.Seek(200 * time.Millisecond)
	p.Seek(3100 * time.Millisecond)
	win.Frame()
	if _, ok := p.ConfirmedPosition(); ok || pixelMatches(true) {
		t.Fatal("old picture or confirmed position survived the replacement seek")
	}
	block.Store(false)
	// Any request that reached the server during the test's blocked window
	// can now proceed. The last seek must be the one shown.
	unblock.Do(func() { close(release) })
	waitForFFmpeg(t, func() bool {
		win.Frame()
		at, confirmed := p.ConfirmedPosition()
		return confirmed && at == 3100*time.Millisecond && pixelMatches(false)
	})
	if !p.Paused() || starts.Load() != 1 || len(firstPCM) != 0 {
		t.Fatal("replacement seek resumed a paused video or submitted PCM")
	}
	select {
	case <-previousRun.done:
	default:
		t.Fatal("replacement picture arrived before the old generation was reaped")
	}

	p.Play()
	if got := ffmpegFirstToneCrossings(t, firstPCM); got < 28 || got > 41 {
		t.Fatalf("expected only the new generation's 880 Hz PCM, got %d crossings in 20 ms", got)
	}
	waitForFFmpeg(t, func() bool { win.Frame(); return p.Ended() })
	if starts.Load() < 2 || closes.Load() != 2 || !pixelMatches(false) {
		t.Fatalf("expected drained final picture and two released audio streams, starts=%d closes=%d", starts.Load(), closes.Load())
	}
	engine.mu.Lock()
	run := engine.run
	engine.mu.Unlock()
	select {
	case <-run.done:
	case <-time.After(5 * time.Second):
		t.Fatal("ended engine retained the reader or FFmpeg process")
	}

	p.Pause()
	p.Seek(500 * time.Millisecond)
	waitForFFmpeg(t, func() bool {
		win.Frame()
		at, confirmed := p.ConfirmedPosition()
		return confirmed && at == 500*time.Millisecond && pixelMatches(true)
	})
	engine.mu.Lock()
	run = engine.run
	engine.mu.Unlock()
	p.Close() // While paused, the bounded queues still have a live producer.
	select {
	case <-run.done:
	case <-time.After(5 * time.Second):
		t.Fatal("closing a paused engine retained the reader or FFmpeg process")
	}
}

type ffmpegSeekTestAudio struct {
	ffmpegTestAudio
	first chan<- []byte
	pcm   []byte
}

func (s *ffmpegSeekTestAudio) write(pcm []byte, gain float64) error {
	const firstBytes = (ffmpegSampleRate / 50) * ffmpegBlockAlign
	if len(s.pcm) < firstBytes {
		s.pcm = append(s.pcm, pcm[:min(len(pcm), firstBytes-len(s.pcm))]...)
		if len(s.pcm) == firstBytes {
			s.first <- s.pcm
		}
	}
	return s.ffmpegTestAudio.write(pcm, gain)
}

func ffmpegFirstToneCrossings(t *testing.T, samples <-chan []byte) int {
	t.Helper()
	select {
	case pcm := <-samples:
		crossings := 0
		positive := int16(binary.LittleEndian.Uint16(pcm)) > 0
		for i := ffmpegBlockAlign; i < len(pcm); i += ffmpegBlockAlign {
			next := int16(binary.LittleEndian.Uint16(pcm[i:])) > 0
			if next != positive {
				crossings++
			}
			positive = next
		}
		return crossings
	case <-time.After(5 * time.Second):
		t.Fatal("expected audio from the selected seek generation")
		return 0
	}
}

func waitForFFmpeg(t *testing.T, predicate func() bool) {
	t.Helper()
	guard := time.NewTimer(5 * time.Second)
	defer guard.Stop()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for !predicate() {
		select {
		case <-guard.C:
			t.Fatal("timed out waiting for the FFmpeg test condition")
		case <-tick.C:
		}
	}
}

func TestFFmpegAudioClockSelectsDuePictureAndFreezesOnUnderrun(t *testing.T) {
	output := make(chan ffmpegPacket)
	sink := &manualFFmpegAudio{}
	s := ffmpegPlayback{openAudio: func() (ffmpegAudio, error) { return sink, nil }, output: output,
		interval: 40 * time.Millisecond, hasAudio: true}
	for i := range 4 {
		s.enqueue(ffmpegPacket{frame: &ffmpegFrame{at: time.Duration(i) * s.interval}})
	}
	s.enqueue(ffmpegPacket{pcm: make([]byte, 120*ffmpegSampleRate*ffmpegBlockAlign/1000)})
	now := time.Now()
	first, _, _ := s.advance(now, false, 1)
	if first == nil || first.at != 0 || sink.started {
		t.Fatal("preroll did not hold the starting picture silently")
	}
	if _, _, err := s.advance(now, true, 1); err != nil || !sink.started {
		t.Fatal("did not prefill and start audio", err)
	}
	sink.played = 85 * time.Millisecond
	due, _, _ := s.advance(now.Add(time.Hour), true, 1)
	if due == nil || due.at != 80*time.Millisecond || s.pos != sink.played {
		t.Fatal("wall time or old video frames overtook the endpoint clock")
	}

	sink.played = 150 * time.Millisecond
	last, state, err := s.advance(now.Add(2*time.Hour), true, 1)
	if err != nil || last == nil || last.at != 120*time.Millisecond || state != media.Buffering ||
		s.pos != 120*time.Millisecond || sink.started || sink.resets != 1 {
		t.Fatalf("underrun did not rebase on the last audio sample: frame=%v state=%v pos=%v, error=%v", last, state, s.pos, err)
	}
}

type manualFFmpegAudio struct {
	started bool
	played  time.Duration
	resets  int
}

func (s *manualFFmpegAudio) start() error { s.started = true; return nil }
func (s *manualFFmpegAudio) stop() error  { s.started = false; return nil }
func (s *manualFFmpegAudio) reset() error { s.played = 0; s.resets++; return nil }
func (s *manualFFmpegAudio) status() (int, int, time.Duration, error) {
	return ffmpegSampleRate, 0, s.played, nil
}
func (*manualFFmpegAudio) write([]byte, float64) error { return nil }
func (*manualFFmpegAudio) close()                      {}

func TestFFmpegRejectsNonLoopbackAndTruncatedOutput(t *testing.T) {
	for _, input := range []string{"https://127.0.0.1:8765/index.m3u8", "http://127.0.0.2:8765/index.m3u8",
		"http://user@127.0.0.1:8765/index.m3u8", "http://localhost:8765/index.m3u8", "http://127.0.0.1/index.m3u8"} {
		if isFFmpegLoopback(input) {
			t.Errorf("accepted %s", input)
		}
	}
	if !isFFmpegLoopback("http://127.0.0.1:8765/index.m3u8") {
		t.Fatal("rejected the app's relay")
	}
	if _, err := openFFmpegAVI(strings.NewReader("RIFF")); err == nil {
		t.Fatal("accepted a truncated decoder header")
	}
}
