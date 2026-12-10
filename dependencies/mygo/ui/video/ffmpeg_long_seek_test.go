//go:build linux || (windows && (amd64 || arm64))

package video

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"sync/atomic"
	"testing"
	"time"
)

func TestFFmpegLongHLSSeekAcrossBoundary(t *testing.T) {
	decoder, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is needed for the synthetic long HLS test")
	}
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, decoder, "-v", "error", "-f", "lavfi",
		"-i", "color=red:size=160x90:rate=24:duration=180",
		"-vf", "drawbox=color=blue:t=fill:enable='gte(t,177)'", "-c:v", "libx264",
		"-preset", "ultrafast", "-pix_fmt", "yuv420p", "-threads:v", "1", "-g", "72", "-sc_threshold", "0",
		"-f", "hls", "-hls_segment_type", "fmp4", "-hls_time", "3", "-hls_playlist_type", "vod",
		"-hls_segment_filename", "part_%d.m4s", "index.m3u8")
	cmd.Dir = dir // Relative filenames in the playlist are portable across OSes.
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate long synthetic HLS: %v (%s)", err, output)
	}
	var firstPart, lastPart atomic.Bool
	files := http.FileServer(http.Dir(dir))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/part_0.m4s":
			firstPart.Store(true)
		case "/part_59.m4s":
			lastPart.Store(true)
		}
		files.ServeHTTP(w, r)
	}))
	defer server.Close()
	for _, target := range []struct {
		at       time.Duration
		wantBlue bool
	}{
		{176750 * time.Millisecond, false},
		{177250 * time.Millisecond, true},
	} {
		t.Run(fmt.Sprint(target.at), func(t *testing.T) {
			firstPart.Store(false)
			lastPart.Store(false)
			start := time.Now()
			var firstFrameLatency time.Duration
			packets := make(chan ffmpegPacket, 2)
			format := make(chan ffmpegOutputFormat, 1)
			done := make(chan error, 1)
			go func() {
				done <- (ffmpegTools{decoder: decoder}).read(ctx, server.URL+"/index.m3u8", target.at, 1, "24", packets, format)
				close(packets)
			}()
			var firstIsBlue, firstFrame, lastIsBlue bool
			for packet := range packets {
				if packet.frame == nil {
					continue
				}
				pixel := packet.frame.picture.RGBA(nil)
				lastIsBlue = pixel[2] > 230 && pixel[0] < 10
				if !firstFrame {
					firstFrame, firstIsBlue = true, lastIsBlue
					firstFrameLatency = time.Since(start)
				}
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			f, ok := <-format
			if !ok || f.audio || !firstFrame || firstIsBlue != target.wantBlue || !lastIsBlue {
				t.Fatalf("wrong frames across the 177 s boundary: first=%t starts_blue=%t ends_blue=%t", firstFrame, firstIsBlue, lastIsBlue)
			}
			if !firstPart.Load() || !lastPart.Load() {
				t.Fatal("expected seek-by-trimming to decode from the first segment to the target")
			}
			t.Logf("180 s HLS, seek %s, first frame after %s", target.at, firstFrameLatency.Round(time.Millisecond))
		})
	}
}
