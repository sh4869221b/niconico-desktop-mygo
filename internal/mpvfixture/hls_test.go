//go:build mygo_experiment_mpv

package mpvfixture

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"testing"
	"time"
)

func TestInputAndVerdict(t *testing.T) {
	if _, err := Open(t.Context(), "https://example.invalid"); err == nil {
		t.Fatal("arbitrary input accepted")
	}
	for _, scenario := range []string{Balanced, Reset} {
		r := Result{Case: scenario, Stop: "terminal", Width: 160, Height: 90, SourceWidth: 160, SourceHeight: 90, RenderWrites: 5, FirstImagePresented: true,
			MarkerRed: true, MarkerBlue: true, OverlayBuilds: 4, VideoOut: "libmpv", AudioOut: "wasapi", Decoder: "no", AudioSamples: 10,
			DurationKnown: true, DurationMS: 12000, PositionKnown: true, PositionMS: 12066, EOFKnown: true, EOF: true, Released: true, MaxAudioMS: 12001}
		if scenario == Reset {
			r.PositionMS = 6066
			r.MaxAudioMS = 6001
		}
		if !r.Pass() {
			t.Fatalf("complete %s rejected: %+v", scenario, r)
		}
		for name, bad := range map[string]func(*Result){
			"missing clock":               func(r *Result) { r.AudioSamples = 0 },
			"null audio":                  func(r *Result) { r.AudioOut = "null" },
			"raster":                      func(r *Result) { r.RasterRequests++ },
			"no renderer acknowledgement": func(r *Result) { r.FirstImagePresented = false },
			"static image":                func(r *Result) { r.MarkerBlue = false },
			"no overlay":                  func(r *Result) { r.OverlayBuilds = 0 },
			"no event or property":        func(r *Result) { r.EOFKnown = false },
			"unreadable END_FILE":         func(r *Result) { r.EndEvents = 1 },
			"stop event":                  func(r *Result) { r.EndEvents = 1; r.EndData = true; r.EndReason = 2 },
			"closed":                      func(r *Result) { r.ClosedAtStop = true },
			"backend error":               func(r *Result) { r.EngineError = true },
			"timeout":                     func(r *Result) { r.Stop = "timeout" },
			"opposite case": func(r *Result) {
				if r.Case == Balanced {
					r.Case = Reset
				} else {
					r.Case = Balanced
				}
			},
		} {
			t.Run(scenario+"/"+name, func(t *testing.T) {
				v := r
				bad(&v)
				if v.Pass() {
					t.Fatal("incomplete evidence accepted")
				}
			})
		}
	}
}

func TestGeneratedHLS(t *testing.T) {
	for _, scenario := range []string{Balanced, Reset} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
			defer cancel()
			s, err := Open(ctx, scenario)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			other, err := http.Get(s.URL() + "/another")
			if err != nil {
				t.Fatal(err)
			}
			other.Body.Close()
			if other.StatusCode != 404 {
				t.Fatal("unexpected path served")
			}
			probe, err := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-show_packets", "-show_streams", "-show_format", "-show_entries", "stream=index,codec_type:packet=stream_index,pts_time,dts_time,duration_time:format=duration", "-of", "json", s.URL()).Output()
			if err != nil {
				t.Fatal(err)
			}
			var data struct {
				Format struct {
					Duration float64 `json:"duration,string"`
				}
				Streams []struct {
					Index int
					Kind  string `json:"codec_type"`
				}
				Packets []struct {
					Stream   int     `json:"stream_index"`
					PTS      float64 `json:"pts_time,string"`
					DTS      float64 `json:"dts_time,string"`
					Duration float64 `json:"duration_time,string"`
				}
			}
			if err := json.Unmarshal(probe, &data); err != nil {
				t.Fatal(err)
			}
			if data.Format.Duration != 12 || len(data.Streams) != 2 {
				t.Fatalf("unexpected declaration: %+v", data.Format)
			}
			wantEnd, wantRewinds := 12., 0
			if scenario == Reset {
				wantEnd, wantRewinds = 6, 1
			}
			seen := map[string]bool{}
			for _, stream := range data.Streams {
				seen[stream.Kind] = true
				var end, last float64
				var packets, rewinds int
				for _, p := range data.Packets {
					if p.Stream != stream.Index {
						continue
					}
					if packets > 0 && last-p.DTS > 0.25 {
						rewinds++
					}
					last = p.DTS
					end = max(end, p.PTS+p.Duration)
					packets++
				}
				t.Logf("%s declared=%.3f end=%.3f rewinds=%d packets=%d", stream.Kind, data.Format.Duration, end, rewinds, packets)
				if packets == 0 || math.Abs(end-wantEnd) > 0.35 || rewinds != wantRewinds {
					t.Fatal("packet timeline differs")
				}
			}
			if !seen["audio"] || !seen["video"] {
				t.Fatal("missing track")
			}
			markers, err := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-loglevel", "error", "-filter_threads", "1", "-i", s.URL(), "-map", "0:v:0", "-vf", "select='eq(n,15)+eq(n,50)',format=rgb24,crop=1:1:8:8", "-fps_mode", "passthrough", "-frames:v", "2", "-threads", "1", "-f", "rawvideo", "-").Output()
			if err != nil || len(markers) != 6 || markers[0] < 160 || markers[1] > 90 || markers[2] > 90 || markers[3] > 90 || markers[4] > 90 || markers[5] < 160 {
				t.Fatalf("synthetic red/blue reference failed: %v", err)
			}
		})
	}
}

// No D3D or sound device is needed. This tests the exact binary's demux/clock
// response only. The GUI receipt separately requires real D3D and WASAPI.
func TestExactWindowsMPVTimeline(t *testing.T) {
	dll := os.Getenv("MYGO_LIBMPV_DLL")
	if runtime.GOOS != "windows" || dll == "" {
		t.Skip("requires pinned Windows x64 LGPL DLL")
	}
	for _, scenario := range []string{Balanced, Reset} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 55*time.Second)
			defer cancel()
			s, err := Open(ctx, scenario)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			output, err := exec.CommandContext(ctx, "python", "timeline_probe.py", dll, strconv.Itoa(int(s.Port))).CombinedOutput()
			if err != nil {
				t.Fatalf("timeline probe: %v %s", err, output)
			}
			var result struct {
				EOF                int
				EndReason          *int `json:"end_reason"`
				EndError           *int `json:"end_error"`
				Position, Duration *float64
				AudioMin           *float64 `json:"audio_min"`
				AudioMax           *float64 `json:"audio_max"`
				AudioSamples       int      `json:"audio_samples"`
				LastAudio          *float64 `json:"last_audio"`
				PositionWithAudio  *float64 `json:"position_with_audio"`
			}
			if err := json.Unmarshal(output, &result); err != nil {
				t.Fatal(err)
			}
			want := 12.
			if scenario == Reset {
				want = 6
			}
			t.Logf("ao=null vo=null %s", output)
			if result.AudioSamples < 2 || result.LastAudio == nil || result.PositionWithAudio == nil || math.Abs(*result.LastAudio-*result.PositionWithAudio) > 1 ||
				result.EOF != 1 && result.EndReason == nil || result.EndReason != nil && *result.EndReason != 0 || result.EndError != nil && *result.EndError != 0 ||
				result.Position == nil || math.Abs(*result.Position-want) > 0.75 || result.Duration == nil || math.Abs(*result.Duration-12) > 0.35 ||
				result.AudioMin == nil || result.AudioMax == nil || *result.AudioMax-*result.AudioMin < 3 || math.Abs(*result.AudioMax-want) > 1 {
				t.Fatal("unexpected clock/EOF observations")
			}
		})
	}
}
