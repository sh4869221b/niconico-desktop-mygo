//go:build linux || (windows && (amd64 || arm64))

package video

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"testing"
	"time"

	"github.com/egoist/mygo/internal/media"
	"github.com/egoist/mygo/internal/scene"
)

func TestFFmpeg720p60TransportPayload(t *testing.T) {
	decoder, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("this payload test uses an installed FFmpeg")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, decoder, "-v", "error", "-f", "lavfi", "-i", "color=red:s=1280x720:r=60:d=1",
		"-f", "lavfi", "-i", "sine=f=880:r=48000:d=1", "-c:v", "libx264", "-preset", "ultrafast", "-threads:v", "2",
		"-vf", "drawbox=x=0:y=0:w=iw:h=ih/2:color=blue:t=fill", "-g", "60", "-pix_fmt", "yuv420p", "-c:a", "aac", "-f", "hls", "-hls_segment_type", "fmp4", "-hls_playlist_type", "vod", "index.m3u8")
	cmd.Dir = t.TempDir()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("make synthetic 720p60 HLS: %v (%s)", err, out)
	}
	server := httptest.NewServer(http.FileServer(http.Dir(cmd.Dir)))
	defer server.Close()
	var controlFrames int
	for _, test := range []struct {
		name          string
		nv12          bool
		bytesPerFrame int64
	}{
		{"BGRA", false, 1280 * 720 * 4},
		{"NV12", true, 1280 * 720 * 3 / 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			stats := new(FFmpegFixtureCounters)
			tools := ffmpegTools{decoder: decoder, nv12: test.nv12, stats: stats}
			packets := make(chan ffmpegPacket, 2)
			format := make(chan ffmpegOutputFormat, 1)
			done := make(chan error, 1)
			begin := time.Now()
			go func() {
				done <- tools.read(ctx, server.URL+"/index.m3u8", 0, 1, "60", packets, format)
				close(packets)
			}()
			frames := 0
			var first media.Picture
			var pcmBytes int
			for p := range packets {
				if p.frame == nil {
					pcmBytes += len(p.pcm)
					continue
				}
				frames++
				pic := p.frame.picture
				if frames == 1 {
					first = pic
				}
				if test.nv12 {
					if s := pic.Surface; s == nil || s.Native != 0 || s.Format != scene.SurfaceNV12 ||
						len(s.Planes[0].Pix) != 1280*720 || len(s.Planes[1].Pix) != 1280*360 {
						t.Error("NV12 did not reach the renderer as two CPU-backed planes")
					}
				} else if pic.Surface != nil {
					t.Error("BGRA control was not the legacy CPU path")
				}
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			f := <-format
			// AAC priming can shift the final CFR frame by one in this
			// fixture. Both transports must preserve the same frame count.
			if !test.nv12 {
				controlFrames = frames
			}
			if frames < 60 || frames > 61 || frames != controlFrames ||
				stats.bytes.Load() != test.bytesPerFrame*int64(frames) || !f.audio || pcmBytes < 48000*4 {
				t.Fatalf("unexpected video or audio: frames=%d videoBytes=%d audioBytes=%d", frames, stats.bytes.Load(), pcmBytes)
			}
			if test.nv12 && stats.converts.Load() != 0 {
				t.Fatal("NV12 was converted before a renderer requested RGBA")
			}
			t.Logf("%s, decode_pipe_wall=%v", stats.Summary(), time.Since(begin).Round(time.Millisecond))
			rgba := first.RGBA(nil)
			top, bottom := 4*(first.W*(first.H/4)+first.W/2), 4*(first.W*(first.H*3/4)+first.W/2)
			if rgba[top+2] < 230 || rgba[top] > 10 || rgba[bottom] < 230 || rgba[bottom+2] > 10 {
				t.Fatal("wrong color or inverted AVI image")
			}
		})
	}
}

func TestFFmpegNV12SourceColor(t *testing.T) {
	m, err := ffmpegNV12Matrix("bt709", "pc")
	if err != nil || m != scene.BT709+scene.FullRange {
		t.Fatalf("wrong full-range BT.709 interpretation: %v %v", m, err)
	}
	if _, err := ffmpegNV12Matrix("bt2020c", "tv"); err == nil {
		t.Fatal("unsupported matrix was silently substituted")
	}
}
