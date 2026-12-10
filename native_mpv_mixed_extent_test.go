//go:build mygo_experiment_mpv

package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Four independently encoded, clear tracks. Every generated fragment is used.
// All arms use identical EXTINF declarations and six unique resources per track.
func mixedTrack(t *testing.T, kind string, seconds int) eosOrigin {
	t.Helper()
	dir := t.TempDir()
	segment := strconv.Itoa(seconds / 6)
	args := []string{"-v", "error", "-nostdin", "-f", "lavfi", "-i"}
	if kind == "audio" {
		args = append(args, "sine=frequency=440:sample_rate=48000", "-c:a", "aac")
		segment = "2.01"
		if seconds == 2 {
			segment = "0.35"
		}
	} else {
		args = append(args, "testsrc2=s=160x90:r=30", "-c:v", "libx264", "-threads:v", "1", "-bf", "0",
			"-g", strconv.Itoa(seconds*30/6), "-sc_threshold", "0", "-pix_fmt", "yuv420p")
	}
	args = append(args, "-t", strconv.Itoa(seconds), "-f", "hls", "-hls_segment_type", "fmp4",
		"-hls_time", segment, "-hls_list_size", "0", "-hls_segment_filename", "part%d.m4s", "media.m3u8")
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	cmd.Dir = dir
	if err := cmd.Run(); err != nil {
		t.Fatal("encoding synthetic track:", err)
	}
	read := func(name string) []byte {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || len(b) == 0 || len(b) > 1<<20 {
			t.Fatal("unexpected synthetic fragment", name)
		}
		return b
	}
	parts, err := filepath.Glob(filepath.Join(dir, "part*.m4s"))
	if err != nil || len(parts) != 6 {
		t.Fatal("fixture did not produce exactly six fragments", kind, seconds, len(parts))
	}
	files := eosOrigin{"/" + kind + "-init.mp4": read("init.mp4")}
	var playlist strings.Builder
	fmt.Fprintf(&playlist, "#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-TARGETDURATION:2\n#EXT-X-MEDIA-SEQUENCE:1\n#EXT-X-MAP:URI=\"%s-init.mp4\"\n", kind)
	seen := make(map[[32]byte]bool)
	for i := range 6 {
		data := read(fmt.Sprintf("part%d.m4s", i))
		sum := sha256.Sum256(data)
		if seen[sum] {
			t.Fatal("duplicate synthetic fragment")
		}
		seen[sum] = true
		name := fmt.Sprintf("%s-%d.m4s", kind, i+1)
		files["/"+name] = data
		fmt.Fprintf(&playlist, "#EXTINF:2.000,\n%s\n", name)
	}
	files["/"+kind+".m3u8"] = []byte(playlist.String() + "#EXT-X-ENDLIST\n")
	return files
}

func mixedFiles(audio, video eosOrigin) eosOrigin {
	out := eosOrigin{"/master.m3u8": []byte("#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"a\",NAME=\"tone\",DEFAULT=YES,AUTOSELECT=YES,URI=\"audio.m3u8\"\n#EXT-X-STREAM-INF:BANDWIDTH=500000,AUDIO=\"a\"\nvideo.m3u8\n")}
	for _, track := range []eosOrigin{audio, video} {
		for name, body := range track {
			out[name] = body
		}
	}
	return out
}

type mixedRelay struct {
	url      string
	relay    *hlsRelay
	handler  http.Handler
	observer *hlsTerminalEvidence
}

func mixedLoopback(t *testing.T, files eosOrigin) *mixedRelay {
	t.Helper()
	m := &mixedRelay{observer: &hlsTerminalEvidence{origin: time.Now()}}
	master := &url.URL{Scheme: "https", Host: deliveryHost, Path: "/master.m3u8"}
	local, p, err := startHLSWithHandler(t.Context(), nativeSource{playlist: master.String()}, func(p *hlsRelay) http.Handler {
		p.client = &http.Client{Transport: files} // memory-only upstream
		m.handler = m.observer.wrap(p)
		target, _ := url.Parse(p.local(master))
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/master.m3u8" { // fixed top-level alias for the raw DLL probe
				r = r.Clone(r.Context())
				r.URL.Path = target.Path
			}
			m.handler.ServeHTTP(w, r)
		})
	})
	if err != nil {
		t.Fatal("synthetic relay setup", err)
	}
	t.Cleanup(func() { p.server.Close() })
	m.url, m.relay = local, p
	return m
}

func (m *mixedRelay) checkCoverage(t *testing.T, aborted bool) {
	t.Helper()
	r := guestReceipt{Relay: m.observer.snapshot()}
	r.classify(guestPlan{Mode: "native", Control: "control"})
	if len(r.Relay.Declarations) != 2 || len(r.Relay.Coverage) != 2 || r.FullTransfers == aborted ||
		r.Relay.InFlight != 0 || r.Relay.HTTP4xx+r.Relay.HTTP5xx != 0 || r.Relay.CoverageIncomplete ||
		r.Relay.CoverageUnmapped+r.Relay.CoverageAmbiguous != 0 {
		t.Fatal("incomplete synthetic coverage", r.Relay)
	}
	for i, c := range r.Relay.Coverage {
		d := r.Relay.Declarations[i]
		if c.Listed != 6 || c.CompleteDistinct != 6 || c.Changed || !d.DurationOK || !d.EndList || d.KeyTagSeen || d.Discontinuities != 0 || d.Sequence != 1 || d.DurationMS != 12000 {
			t.Fatal("synthetic declaration or coverage changed", c, d)
		}
	}
	var want uint64
	if aborted {
		want = 1
	}
	if r.Relay.Cancelled != want || r.Relay.PartialOrFailed != want {
		t.Fatal("wrong interruption counters", r.Relay)
	}
}

type mixedCancelledWriter struct {
	http.ResponseWriter
	cancel context.CancelFunc
}

func (w mixedCancelledWriter) Write(b []byte) (int, error) {
	n, _ := w.ResponseWriter.Write(b[:min(32, len(b))])
	w.cancel()
	return n, io.ErrClosedPipe
}

// Model one abandoned response for a known ordinal before a separate reader
// opens the whole asset. This does not assert which request the real client canceled.
func (m *mixedRelay) cancelOne206(t *testing.T) {
	t.Helper()
	local := func(path string) string {
		return m.relay.local(&url.URL{Scheme: "https", Host: deliveryHost, Path: path})
	}
	prime := httptest.NewRecorder()
	m.handler.ServeHTTP(prime, httptest.NewRequest(http.MethodGet, local("/video.m3u8"), nil))
	if prime.Code != 200 {
		t.Fatal("failed to register synthetic playlist")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, local("/video-1.m4s"), nil).WithContext(ctx)
	req.Header.Set("Range", "bytes=0-")
	rec := httptest.NewRecorder()
	m.handler.ServeHTTP(mixedCancelledWriter{rec, cancel}, req)
	view := m.observer.snapshot()
	span := hlsReturnedRange(rec.Header().Get("Content-Range"))
	if rec.Code != 206 || span.Total == nil || *span.Total <= 32 || rec.Body.Len() != 32 ||
		len(view.Coverage) != 1 || view.Coverage[0].CompleteDistinct != 0 || view.Coverage[0].MatchedAttempts != 1 ||
		view.PartialOrFailed != 1 || view.Cancelled != 1 {
		t.Fatal("synthetic interrupted 206 went unobserved")
	}
}

func mixedPacketEnd(t *testing.T, packets []eosPacket, want int) float64 {
	t.Helper()
	if len(packets) == 0 || math.Abs(packets[0].PTS) > .08 {
		t.Fatal("missing synthetic start")
	}
	for i, p := range packets {
		if i > 0 && (p.DTS <= packets[i-1].DTS || p.PTS <= packets[i-1].PTS) {
			t.Fatal("nonmonotone generated clock")
		}
	}
	last := packets[len(packets)-1]
	end := last.PTS + last.Duration
	if math.Abs(end-float64(want)) > .08 {
		t.Fatal("unexpected synthetic packet extent", end, want)
	}
	return end
}

func TestMixedExtent(t *testing.T) {
	fullA, shortA := mixedTrack(t, "audio", 12), mixedTrack(t, "audio", 2)
	fullV, shortV := mixedTrack(t, "video", 12), mixedTrack(t, "video", 6)
	for _, tc := range []struct {
		name               string
		a, v               eosOrigin
		audioEnd, videoEnd int
		abort              bool
	}{
		{"balanced", fullA, fullV, 12, 12, false},
		{"short-audio", shortA, fullV, 2, 12, false},
		{"mixed", shortA, shortV, 2, 6, false},
		{"balanced-after-cancel", fullA, fullV, 12, 12, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := mixedFiles(tc.a, tc.v)
			direct, err := openEOS(files, false)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { direct.server.Close() })
			control := eosProbe(t, direct.url())
			m := mixedLoopback(t, files)
			if tc.abort {
				m.cancelOne206(t)
			}
			got := eosProbe(t, m.url)
			if !reflect.DeepEqual(control, got) || math.Abs(got.duration-12) > .02 {
				t.Fatal("direct/relay packet identity, timing, count, order or declaration changed")
			}
			m.checkCoverage(t, tc.abort)
			a, v := got.tracks["audio"].packets, got.tracks["video"].packets
			t.Logf("ffprobe declaration=12 audio=%d/%.3fs video=%d/%.3fs strictIncreasing=true directEqualsRelay=true complete=6+6 fullTransfers=%t",
				len(a), mixedPacketEnd(t, a, tc.audioEnd), len(v), mixedPacketEnd(t, v, tc.videoEnd), !tc.abort)
			t.Run("pinned-windows", func(t *testing.T) {
				dll := os.Getenv("MYGO_LIBMPV_DLL")
				if runtime.GOOS != "windows" || dll == "" {
					t.Skip("official Windows x64 libmpv required")
				}
				// Fresh receiver/counters; FFprobe cannot satisfy the DLL's coverage.
				mpvRelay := mixedLoopback(t, files)
				if tc.abort {
					mpvRelay.cancelOne206(t)
				}
				base, _ := url.Parse(mpvRelay.url)
				t.Run("relay", func(t *testing.T) { mixedDLL(t, dll, base.Port(), control) })
				mpvRelay.checkCoverage(t, tc.abort)
				if tc.name == "mixed" {
					t.Run("direct", func(t *testing.T) { mixedDLL(t, dll, strconv.Itoa(int(direct.port)), control) })
				}
			})
		})
	}
}

func mixedDLL(t *testing.T, dll, port string, packets eosPackets) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, "python", "internal/mpvfixture/timeline_probe.py", dll, port, "mixed").Output()
	if err != nil {
		t.Fatal("generated raw DLL probe failed", err)
	}
	var s struct {
		EOF                int
		Position, Duration *float64
		AudioMin           *float64                      `json:"audio_min"`
		AudioMax           *float64                      `json:"audio_max"`
		AudioSamples       int                           `json:"audio_samples"`
		LastAudioPos       *float64                      `json:"position_with_audio"`
		AudioUnavailableAt *float64                      `json:"first_audio_absent_pos"`
		AudioReturned      bool                          `json:"audio_returned"`
		LavfHLS            bool                          `json:"lavf_hls"`
		FFmpegPinned       bool                          `json:"ffmpeg_pinned"`
		Back               int                           `json:"position_rewinds"`
		ReaderWall         *float64                      `json:"reader_eof_wall"`
		PlayerWall         *float64                      `json:"terminal_wall"`
		EndReason          *int                          `json:"end_reason"`
		EndError           *int                          `json:"end_error"`
		Cache              map[string]map[string]float64 `json:"cache_max"`
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	t.Logf("raw DLL %s", strings.TrimSpace(string(raw)))
	if !s.LavfHLS || !s.FFmpegPinned {
		t.Fatal("unexpected demuxer or FFmpeg revision")
	}
	if s.EOF != 1 || s.Position == nil || s.Duration == nil || s.ReaderWall == nil || s.PlayerWall == nil ||
		*s.ReaderWall >= *s.PlayerWall || s.Back != 0 || math.Abs(*s.Duration-packets.duration) > .12 ||
		(s.EndReason == nil) != (s.EndError == nil) || s.EndReason != nil && (*s.EndReason != 0 || *s.EndError != 0) {
		t.Fatal("missing or contradictory independent terminal observations")
	}
	last := func(kind string) eosPacket { stream := packets.tracks[kind].packets; return stream[len(stream)-1] }
	for _, kind := range []string{"audio", "video"} {
		end, ok := s.Cache[kind]["cache-end"]
		reader, seen := s.Cache[kind]["reader-pts"]
		if !ok || !seen || reader > end+.001 || math.Abs(end-last(kind).DTS) > .002 {
			t.Fatal("per-type queue end disagrees with independent packet DTS", kind)
		}
	}
	audio, vid := last("audio"), last("video")
	if math.Abs(*s.Position-vid.PTS) > vid.Duration+.001 {
		t.Fatal("player cursor outside final video frame")
	}
	// audio-pts subtracts output delay and disappears once the audio state
	// reaches EOF. It can qualify progress, not the final packet timestamp.
	if s.AudioMin == nil || s.AudioMax == nil || s.LastAudioPos == nil || s.AudioSamples < 2 ||
		*s.AudioMax-*s.AudioMin < 1 || *s.AudioMax > audio.PTS+audio.Duration+.002 ||
		math.Abs(*s.LastAudioPos-*s.AudioMax) > 2*vid.Duration+.002 {
		t.Fatal("missing measured audio clock progress alongside video")
	}
	if audio.PTS+audio.Duration < vid.PTS {
		if s.AudioUnavailableAt == nil || s.AudioReturned || *s.AudioUnavailableAt < *s.LastAudioPos ||
			*s.AudioUnavailableAt > audio.PTS+audio.Duration+2*vid.Duration ||
			*s.Position-*s.AudioUnavailableAt < 3 {
			t.Fatal("short audio did not become unavailable while video continued")
		}
	}
}
