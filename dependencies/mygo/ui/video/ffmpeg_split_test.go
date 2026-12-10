//go:build linux || (windows && (amd64 || arm64))

package video

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/internal/media"
)

func TestFFmpegHLSSplitKeepsCommonTimelineAndBytes(t *testing.T) {
	decoder, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is needed for the synthetic split test")
	}
	probe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("ffprobe is needed for the synthetic split test")
	}
	for _, offset := range []string{"0", "0.25"} {
		t.Run(offset, func(t *testing.T) {
			dir := t.TempDir()
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, decoder, "-v", "error", "-f", "lavfi", "-i", "testsrc2=s=96x64:r=30:d=3",
				"-itsoffset", offset, "-f", "lavfi", "-i", "sine=f=880:r=48000:d=2.75",
				"-c:v", "libx264", "-threads:v", "1", "-g", "30", "-sc_threshold", "0", "-c:a", "aac",
				"-f", "hls", "-hls_segment_type", "fmp4", "-hls_time", "1", "-hls_playlist_type", "vod", "index.m3u8")
			cmd.Dir = dir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("generate split test HLS: %v (%s)", err, out)
			}
			server := httptest.NewServer(http.FileServer(http.Dir(dir)))
			defer server.Close()
			input := server.URL + "/index.m3u8"
			for _, at := range []time.Duration{0, 1750 * time.Millisecond} {
				t.Run(at.String(), func(t *testing.T) {
					tools := ffmpegTools{decoder: decoder, probe: probe, nv12: true}
					joint := ffmpegTrackSignature(t, ctx, tools, input, at)
					tools.split = true
					split := ffmpegTrackSignature(t, ctx, tools, input, at)
					if !reflect.DeepEqual(joint, split) || len(split.times) == 0 || split.samples == 0 {
						t.Fatalf("split changed media: joint=%+v split=%+v", joint, split)
					}
				})
			}
		})
	}
}

type ffmpegSignature struct {
	times            []time.Duration
	samples          int
	videoSHA, pcmSHA string
}

func ffmpegTrackSignature(t *testing.T, parent context.Context, tools ffmpegTools, input string, at time.Duration) ffmpegSignature {
	t.Helper()
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	info, err := tools.mediaInfo(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	tools.matrix = info.matrix
	videoOut, format, result := make(chan ffmpegPacket, 2), make(chan ffmpegOutputFormat, 1), make(chan error, 2)
	parts := 1
	var pcmOut chan []byte
	if tools.split {
		parts++
		pcmOut = make(chan []byte, 2)
		go func(out chan []byte) {
			defer close(out)
			result <- tools.readPCM(ctx, input, info.origin, at, 1, out)
		}(pcmOut)
	}
	go func(out chan ffmpegPacket) {
		defer close(out)
		result <- tools.readAVI(ctx, input, at, 1, info.fps, info.origin, out, format)
	}(videoOut)
	var signature ffmpegSignature
	videoHash, pcmHash := sha256.New(), sha256.New()
	for videoOut != nil || pcmOut != nil {
		select {
		case packet, ok := <-videoOut:
			if !ok {
				videoOut = nil
			} else if packet.frame == nil {
				pcmHash.Write(packet.pcm)
				signature.samples += len(packet.pcm) / ffmpegBlockAlign
			} else {
				signature.times = append(signature.times, packet.frame.at)
				for _, plane := range packet.frame.picture.Surface.Planes {
					videoHash.Write(plane.Pix)
				}
			}
		case pcm, ok := <-pcmOut:
			if !ok {
				pcmOut = nil
			} else {
				pcmHash.Write(pcm)
				signature.samples += len(pcm) / ffmpegBlockAlign
			}
		}
	}
	for range parts {
		if err := <-result; err != nil {
			t.Fatal(err)
		}
	}
	signature.videoSHA, signature.pcmSHA = hex.EncodeToString(videoHash.Sum(nil)), hex.EncodeToString(pcmHash.Sum(nil))
	return signature
}

func TestFFmpegHLSSplitFailureCancelsOtherDecoder(t *testing.T) {
	decoder, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is needed for the split decoder cancellation test")
	}
	blocked, cancelled := make(chan struct{}), make(chan struct{})
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			close(blocked)
			<-r.Context().Done()
			close(cancelled)
			return
		}
		<-blocked // the sibling has an in-flight request when this decoder fails
		http.NotFound(w, r)
	}))
	defer server.Close()
	engine := newFFmpegEngine(t.Context(), server.URL+"/index.m3u8", ffmpegTools{decoder: decoder, split: true}, nil)
	defer engine.Close()
	engine.info, engine.probed = ffmpegMediaInfo{fps: "30", origin: "0.000000"}, true
	engine.Frame(time.Now())
	waitForFFmpeg(t, func() bool {
		state, err := engine.State()
		if state == media.Failed {
			if err == nil || !strings.Contains(err.Error(), "FFmpeg split") {
				t.Fatalf("lost the failed child's error: %v", err)
			}
			return true
		}
		return false
	})
	select {
	case <-cancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("sibling HTTP request was not cancelled")
	}
	select {
	case <-engine.run.done:
	case <-time.After(5 * time.Second):
		t.Fatal("sibling process was not reaped")
	}
}
