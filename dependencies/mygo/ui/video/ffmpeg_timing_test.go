//go:build linux || (windows && (amd64 || arm64))

package video

import (
	"context"
	"encoding/binary"
	"errors"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"testing"
	"time"
)

func TestFFmpegHLSPreservesAudioOffsetAcrossBoundaryAndSeek(t *testing.T) {
	decoder, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is needed for the synthetic timing test")
	}
	probe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("ffprobe is needed for the synthetic timing test")
	}
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	// The first flash is centered on each segment boundary. The audio
	// stream has an actual later PTS, and beeps 250 ms after each flash.
	cmd := exec.CommandContext(ctx, decoder, "-v", "error", "-f", "lavfi", "-i", "color=black:size=96x64:rate=30:duration=4",
		"-itsoffset", "0.25", "-f", "lavfi", "-i", `aevalsrc=if(lt(mod(t\,1)\,0.09)\,0.6*sin(2*PI*880*t)\,0):s=48000:d=3.75`,
		"-vf", "drawbox=color=white:t=fill:enable='lt(mod(t,1),0.09)'", "-c:v", "libx264", "-threads:v", "1",
		"-g", "30", "-sc_threshold", "0", "-c:a", "aac", "-f", "hls", "-hls_segment_type", "fmp4", "-hls_time", "1",
		"-hls_playlist_type", "vod", "-var_stream_map", "v:0,agroup:sound a:0,agroup:sound,default:yes", "-master_pl_name", "index.m3u8",
		"-hls_segment_filename", "part%v_%d.m4s", "variant%v.m3u8")
	cmd.Dir = dir // Relative filenames in the playlist are portable across OSes.
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate synthetic timing HLS: %v (%s)", err, output)
	}
	server := httptest.NewServer(http.FileServer(http.Dir(dir)))
	defer server.Close()
	for _, format := range []string{"BGRA", "NV12"} {
		t.Run(format, func(t *testing.T) {
			checkFFmpegAVOffset(t, ctx, server.URL, ffmpegTools{decoder: decoder, probe: probe, nv12: format == "NV12"})
		})
	}
}

func checkFFmpegAVOffset(t *testing.T, ctx context.Context, base string, tools ffmpegTools) {
	t.Helper()
	input := base + "/index.m3u8"
	info, err := tools.mediaInfo(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	tools.matrix = info.matrix
	for _, at := range []time.Duration{0, 1750 * time.Millisecond} {
		t.Run(at.String(), func(t *testing.T) {
			packets := make(chan ffmpegPacket, 2)
			format := make(chan ffmpegOutputFormat, 1)
			done := make(chan error, 1)
			go func() {
				done <- tools.read(ctx, input, at, 1, info.fps, packets, format)
				close(packets)
			}()
			var flash, beep []time.Duration
			var seenVideo, white, loud bool
			var frames int64
			for packet := range packets {
				if f := packet.frame; f != nil {
					pixels := f.picture.RGBA(nil)
					next := pixels[0] > 220
					if next && (!seenVideo || !white) {
						flash = append(flash, f.at+at)
					}
					white, seenVideo = next, true
				} else {
					for i := 0; i < len(packet.pcm); i += ffmpegBlockAlign {
						sample := int16(binary.LittleEndian.Uint16(packet.pcm[i:]))
						if !loud && (sample > 3000 || sample < -3000) {
							beep = append(beep, ffmpegPCMTime(frames)+at)
							loud = true
						}
						frames++
						if n := len(beep); loud && ffmpegPCMTime(frames)+at-beep[n-1] >= 150*time.Millisecond {
							loud = false
						}
					}
				}
			}
			if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			t.Logf("decoded flashes %v, tones %v", flash, beep)
			if len(flash) < 2 || len(beep) < 2 || len(beep) != len(flash) {
				t.Fatalf("missing timing samples")
			}
			for i := range flash {
				delta := beep[i] - flash[i]
				const expected = 250 * time.Millisecond
				if delta < expected-40*time.Millisecond || delta > expected+40*time.Millisecond {
					t.Fatalf("tone/flash offset at %v = %v", flash[i], delta)
				}
			}
		})
	}
}
