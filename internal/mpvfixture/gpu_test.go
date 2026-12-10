//go:build mygo_experiment_mpv

package mpvfixture

import (
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/video"
)

func completeGPUFixture() Result {
	a := video.MPVFixtureAdapter{LUID: "0000000000000001", Vendor: 0x8086, Device: 1}
	d := video.MPVDecodeSample{HWDec: "d3d11va", Codec: "h264", DecoderName: "h264", DecoderFormat: "d3d11", BackingFormat: "nv12", VOFormat: "d3d11"}
	return Result{Case: CommonGPU, Stop: "terminal", SourceWidth: 1280, SourceHeight: 720, Width: 1280, Height: 720, RenderWrites: 660,
		FirstImagePresented: true, VideoOut: "libmpv", OverlayBuilds: 80, DurationKnown: true, PositionKnown: true, EOFKnown: true, EOF: true,
		DurationMS: 20000, PositionMS: 20020, Released: true, GPU: GPUResult{Requested: "native", AssetSHA256: strings.Repeat("a", 64), OverlayAfterSeek: 30,
			Path: video.MPVFixturePath{H264NV12Capability: "supported", Selected: a, Producer: a, Consumer: a, BeforeSeek: d, AfterSeek: d,
				ProbeAttempts: 4, ProbeReadBytes: 16, SeekIssued: true, SeekConfirmed: true, SeekConfirmedMS: 12250, Maroon: true, Flash: true, MaroonAfterSeek: true, ContainerFPS: 60}}}
}

func TestGPUModesAndEvidence(t *testing.T) {
	for _, s := range []string{"", "auto", "d3d11va", "native=1", "https://invalid.invalid"} {
		if _, ok := GPUOption(s); ok {
			t.Fatal(s)
		}
	}
	for mode, want := range map[string]string{"native": "d3d11va", "copyback": "d3d11va-copy", "software": "no"} {
		if got, ok := GPUOption(mode); !ok || got != want {
			t.Fatalf("%s %s", mode, got)
		}
	}
	r := completeGPUFixture()
	q := r.QualifyGPU()
	if !q.ModePassed || !q.NativeGPUOK || q.WASAPIClockOK || q.DecodeAdapterLUID != r.GPU.Path.Selected.LUID {
		t.Fatalf("native %+v", q)
	}
	for _, tt := range []struct{ mode, hw, fmt, class, host string }{
		{"copyback", "d3d11va-copy", "nv12", "d3d11va-copyback", "download-and-upload"},
		{"software", "no", "yuv420p", "software", "system-memory-decode-and-upload"},
	} {
		v := r
		s := v.GPU.Path.BeforeSeek
		s.HWDec, s.DecoderFormat, s.VOFormat, s.BackingFormat = tt.hw, tt.fmt, tt.fmt, ""
		v.GPU.Path.BeforeSeek, v.GPU.Path.AfterSeek = s, s
		v.GPU.Requested = tt.mode
		q := v.QualifyGPU()
		if !q.ModePassed || q.NativeGPUOK || q.ObservedClass != tt.class || q.FullFrameCPUPath != tt.host || q.DecodeAdapterLUID != "" {
			t.Fatalf("%s %+v", tt.mode, q)
		}
		v.GPU.Requested = "native"
		if v.QualifyGPU().ModePassed {
			t.Fatal("native accepted fallback", tt.mode)
		}
	}
	for label, edit := range map[string]func(*Result){
		"unverified H264 profile":           func(r *Result) { r.GPU.Path.H264NV12Capability = "unknown" },
		"unknown decoding":                  func(r *Result) { r.GPU.Path.BeforeSeek.HWDec = "" },
		"system memory after native decode": func(r *Result) { r.GPU.Path.BeforeSeek.VOFormat = "nv12" },
		"other output format":               func(r *Result) { r.GPU.Path.AfterSeek.BackingFormat = "p010" },
		"not H.264":                         func(r *Result) { r.GPU.Path.BeforeSeek.Codec = "vp9" },
		"decoder unknown":                   func(r *Result) { r.GPU.Path.AfterSeek.DecoderName = "" },
		"momentary fallback":                func(r *Result) { r.GPU.Path.DecodeChanged = true },
		"changed consumer":                  func(r *Result) { r.GPU.Path.ConsumerConflict = true },
		"producer drift":                    func(r *Result) { r.GPU.Path.Producer.LUID = "02" },
		"consumer drift":                    func(r *Result) { r.GPU.Path.Consumer.LUID = "02" },
		"unseen consumer":                   func(r *Result) { r.GPU.Path.Consumer.LUID = "" },
		"software adapter": func(r *Result) {
			a := r.GPU.Path.Selected
			a.Software = true
			r.GPU.Path.Selected, r.GPU.Path.Producer, r.GPU.Path.Consumer = a, a, a
		},
		"raster attempt":        func(r *Result) { r.RasterRequests++ },
		"no draw after seek":    func(r *Result) { r.GPU.Path.MaroonAfterSeek = false },
		"wrong seek":            func(r *Result) { r.GPU.Path.SeekConfirmedMS = 3200 },
		"unconfirmed seek":      func(r *Result) { r.GPU.Path.SeekConfirmed = false },
		"missing overlay":       func(r *Result) { r.GPU.OverlayAfterSeek = 0 },
		"source size":           func(r *Result) { r.SourceHeight = 360 },
		"render target only":    func(r *Result) { r.GPU.Path.ContainerFPS = 30 },
		"early EOF":             func(r *Result) { r.PositionMS = 6360 },
		"closed first":          func(r *Result) { r.ClosedAtStop = true },
		"shutdown timeout":      func(r *Result) { r.Released = false },
		"unknown EOF":           func(r *Result) { r.EOFKnown = false },
		"unbounded pixel probe": func(r *Result) { r.GPU.Path.ProbeAttempts = 49 },
	} {
		t.Run(label, func(t *testing.T) {
			v := r
			edit(&v)
			if v.QualifyGPU().ModePassed {
				t.Fatal("false hardware pass")
			}
		})
	}
}

func TestCommon720(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg unavailable")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	s, err := OpenCommon(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	out, err := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-show_streams", "-show_format", "-show_entries",
		"stream=codec_name,width,height,avg_frame_rate:format=duration", "-of", "json", s.URL()).Output()
	if err != nil {
		t.Fatal(err)
	}
	var ref struct {
		Streams []struct {
			Codec         string `json:"codec_name"`
			Width, Height int
			FPS           string `json:"avg_frame_rate"`
		}
		Format struct {
			Duration float64 `json:"duration,string"`
		}
	}
	if err := json.Unmarshal(out, &ref); err != nil {
		t.Fatal(err)
	}
	if len(ref.Streams) != 2 || ref.Streams[0].Codec != "h264" || ref.Streams[0].Width != 1280 || ref.Streams[0].Height != 720 ||
		ref.Streams[0].FPS != "60/1" || ref.Streams[1].Codec != "aac" || ref.Format.Duration != 20 || len(s.Digest) != 64 {
		t.Fatalf("fixture %+v", ref)
	}
	t.Logf("common 720p60/20s H.264/AAC SHA256 %s", s.Digest)
}
