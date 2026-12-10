//go:build mygo_experiment_mpv

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/video"
)

func eosTestArchive(t *testing.T) (string, string) {
	t.Helper()
	python := "python3"
	if runtime.GOOS == "windows" {
		python = "python"
	}
	path := filepath.Join(t.TempDir(), eosArchiveName)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, python, "internal/mpvfixture/eos_generate.py", path).CombinedOutput()
	if err != nil {
		t.Fatalf("generating controls: %v %s", err, b)
	}
	pin := strings.TrimSpace(string(b))
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256(raw)
	if pin != hex.EncodeToString(h[:]) {
		t.Fatal("independent input hash mismatch")
	}
	return path, pin
}

type eosPacket struct {
	Index    int     `json:"stream_index"`
	PTS      float64 `json:"pts_time,string"`
	DTS      float64 `json:"dts_time,string"`
	Duration float64 `json:"duration_time,string"`
	Hash     string  `json:"data_hash"`
}
type eosPacketTrack struct{ packets []eosPacket }
type eosPackets struct {
	tracks          map[string]eosPacketTrack
	start, duration float64
}

func eosProbe(t *testing.T, input string) eosPackets {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-show_packets", "-show_format", "-show_streams", "-show_entries", "packet=stream_index,pts_time,dts_time,duration_time,data_hash:stream=index,codec_type:format=start_time,duration", "-show_data_hash", "sha256", "-of", "json", input).Output()
	if err != nil {
		t.Fatal("FFprobe failed", err)
	}
	var v struct {
		Streams []struct {
			Index int
			Kind  string `json:"codec_type"`
		}
		Packets []eosPacket
		Format  struct {
			Start    float64 `json:"start_time,string"`
			Duration float64 `json:"duration,string"`
		}
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	out := eosPackets{map[string]eosPacketTrack{}, v.Format.Start, v.Format.Duration}
	if len(v.Streams) != 2 {
		t.Fatal("missing streams")
	}
	for _, s := range v.Streams {
		var tr eosPacketTrack
		for _, p := range v.Packets {
			if p.Index == s.Index {
				if !strings.HasPrefix(p.Hash, "SHA256:") || len(p.Hash) != 71 || p.Duration <= 0 {
					t.Fatal("packet evidence unavailable")
				}
				tr.packets = append(tr.packets, p)
			}
		}
		out.tracks[s.Kind] = tr
	}
	return out
}

func TestEOSPacketBoundaries(t *testing.T) {
	path, pin := eosTestArchive(t)
	if _, err := eosAssets(path, strings.Repeat("0", 64), "control"); err == nil {
		t.Fatal("foreign fixture accepted")
	}
	if _, err := eosAssets(path, pin, "../video"); err == nil {
		t.Fatal("arbitrary input accepted")
	}
	var baseline eosPackets
	for _, arm := range []string{"control", "rewind", "offset", "declaration"} {
		files, err := eosAssets(path, pin, arm)
		if err != nil {
			t.Fatal(err)
		}
		direct, err := openEOS(files, false)
		if err != nil {
			t.Fatal(err)
		}
		a := eosProbe(t, direct.url())
		direct.server.Close()
		relayed, err := openEOS(files, true)
		if err != nil {
			t.Fatal(err)
		}
		b := eosProbe(t, relayed.url())
		relayed.server.Close()
		if !reflect.DeepEqual(a, b) {
			t.Fatal(arm, "relay changed packet bytes, timestamps, duration or order")
		}
		if arm == "control" {
			baseline = a
		}
		wantDuration, wantStart := 12., 0.
		if arm == "declaration" {
			wantDuration = 24
		}
		if arm == "offset" {
			wantStart = 64
		}
		if math.Abs(a.duration-wantDuration) > .15 || math.Abs(a.start-wantStart) > .15 {
			t.Fatal(arm, "container clock", a.start, a.duration)
		}
		for _, kind := range []string{"audio", "video"} {
			packets := a.tracks[kind].packets
			ref := baseline.tracks[kind].packets
			if len(packets) != len(ref) || kind == "video" && len(packets) != 360 || kind == "audio" && (len(packets) < 560 || len(packets) > 568) {
				t.Fatal("packet count", arm, kind, len(packets))
			}
			rewinds := 0
			maxEnd := 0.
			second := false
			unique := map[string]bool{}
			for i, p := range packets {
				base := ref[i]
				if p.Hash != base.Hash || p.Duration != base.Duration {
					t.Fatal("payload, order or duration changed", arm, kind, i)
				}
				unique[p.Hash] = true
				if i > 0 && packets[i-1].DTS-p.DTS > .25 {
					rewinds++
					second = true
				}
				delta := wantStart
				if arm == "rewind" && second {
					delta = -6
				}
				if math.Abs((p.DTS-base.DTS)-delta) > .001 || math.Abs((p.PTS-base.PTS)-delta) > .001 {
					t.Fatal("unexpected timestamp delta", arm, kind, i)
				}
				maxEnd = max(maxEnd, p.PTS+p.Duration)
			}
			if len(unique) < len(packets)/2 {
				t.Fatal("not enough distinct content", kind)
			}
			wantRewinds := 0
			end := 12. + wantStart
			if arm == "rewind" {
				wantRewinds = 1
				end = 6
			}
			if rewinds != wantRewinds || math.Abs(maxEnd-end) > .18 {
				t.Fatal(arm, kind, rewinds, maxEnd)
			}
			t.Logf("%s %s packets=%d rewinds=%d end=%.5f declaration=%.3f start=%.3f direct=relay", arm, kind, len(packets), rewinds, maxEnd, a.duration, a.start)
		}
	}
}

// The raw client bypasses the application's player, render context, and event
// adapter. A native-GPU result is a separate gate in the normal GUI handler.
func TestEOSExactWindows(t *testing.T) {
	dll := os.Getenv("MYGO_LIBMPV_DLL")
	if runtime.GOOS != "windows" || dll == "" {
		t.Skip("pinned Windows x64 libmpv required")
	}
	path, pin := eosTestArchive(t)
	for _, item := range []struct {
		arm   string
		relay bool
	}{{"control", true}, {"rewind", false}, {"rewind", true}, {"offset", true}, {"declaration", true}} {
		files, err := eosAssets(path, pin, item.arm)
		if err != nil {
			t.Fatal(err)
		}
		s, err := openEOS(files, item.relay)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		raw, err := exec.CommandContext(ctx, "python", "internal/mpvfixture/timeline_probe.py", dll, strconv.Itoa(int(s.port))).CombinedOutput()
		cancel()
		s.server.Close()
		if err != nil {
			t.Fatalf("%s: %v", item.arm, err)
		}
		var v struct {
			EOF                int
			Position, Duration *float64
			Reason             *int     `json:"end_reason"`
			Error              *int     `json:"end_error"`
			RestartToEOF       *float64 `json:"restart_to_eof_s"`
			MaxAudio           *float64 `json:"audio_max"`
		}
		if json.Unmarshal(raw, &v) != nil || v.Position == nil || v.Duration == nil || v.RestartToEOF == nil || v.MaxAudio == nil || v.EOF != 1 && v.Reason == nil || v.Reason != nil && (*v.Reason != 0 || v.Error == nil || *v.Error != 0) {
			t.Fatal("incomplete native terminal", item.arm)
		}
		t.Logf("raw_dll case=%s relay=%t %s", item.arm, item.relay, strings.TrimSpace(string(raw)))
		want := 12.
		decl := 12.
		if item.arm == "rewind" {
			want = 6
		}
		if item.arm == "declaration" {
			decl = 24
		}
		if math.Abs(*v.Position-want) > .8 || math.Abs(*v.Duration-decl) > .5 || math.Abs(*v.MaxAudio-want) > 1 {
			t.Fatal("unexpected native timeline", item.arm)
		}
	}
}

func TestEOSEvidence(t *testing.T) {
	r := eosReceipt{}
	r.Case = "rewind"
	r.Stop = "terminal"
	r.SourceWidth, r.Width = 1280, 1280
	r.SourceHeight, r.Height = 720, 720
	r.GPU.Path.Selected = video.MPVFixtureAdapter{LUID: "test", Vendor: 0x8086}
	r.GPU.Path.Producer, r.GPU.Path.Consumer = r.GPU.Path.Selected, r.GPU.Path.Selected
	r.GPU.Path.H264NV12Capability = "supported"
	r.Decoder, r.VideoOut, r.AudioOut = "d3d11va", "libmpv", "wasapi"
	r.OverlayBuilds, r.AudioSamples, r.MaxAudioMS = 3, 7, 6033
	r.FirstImagePresented, r.Released, r.PositionKnown, r.DurationKnown, r.EOFKnown, r.EOF, r.StartToTerminalKnown = true, true, true, true, true, true, true
	r.DurationMS, r.PositionMS, r.FirstPictureToTerminalMS = 12000, 6033, 6000
	r.Epochs.Attempts, r.Epochs.ReadBytes = 8, 32
	s := video.MPVDecodeSample{HWDec: "d3d11va", Codec: "h264", DecoderName: "h264", DecoderFormat: "d3d11", BackingFormat: "nv12", VOFormat: "d3d11"}
	for i := 0; i < 2; i++ {
		m := &r.Epochs.Phases[i]
		m.Seen, m.WallMS, m.Decode = true, int64(100+3000*i), s
	}
	r.classify()
	if r.PlaybackGate != "early-cursor-reproduced" || r.AllPhasesRendered {
		t.Fatal(r.PlaybackGate)
	}
	for i, change := range []func(*eosReceipt){func(x *eosReceipt) { x.EOF = false }, func(x *eosReceipt) { x.EndEvents = 1 }, func(x *eosReceipt) { x.ClosedAtStop = true }, func(x *eosReceipt) { x.Epochs.Phases[1].Decode.HWDec = "d3d11va-copy" }, func(x *eosReceipt) { x.RasterRequests = 1 }, func(x *eosReceipt) { x.GPU.Path.Consumer.LUID = "other" }, func(x *eosReceipt) { x.OverlayBuilds = 0 }, func(x *eosReceipt) { x.AudioOut = "null" }, func(x *eosReceipt) { x.StartToTerminalKnown = false }, func(x *eosReceipt) { x.Epochs.Attempts = 65 }} {
		x := r
		change(&x)
		x.classify()
		if x.PlaybackGate != "unknown" {
			t.Fatalf("missing evidence %d accepted", i)
		}
	}
	r.Case = "control"
	r.MaxAudioMS, r.PositionMS, r.FirstPictureToTerminalMS = 12000, 12033, 12000
	r.classify()
	if r.PlaybackGate != "unknown" {
		t.Fatal("missing tail accepted")
	}
	for i := 2; i < 4; i++ {
		m := &r.Epochs.Phases[i]
		m.Seen, m.WallMS, m.Decode = true, int64(100+3000*i), s
	}
	r.classify()
	if r.PlaybackGate != "twelve-second-media-observed" {
		t.Fatal(r.PlaybackGate)
	}
	for i, pixel := range [][4]byte{{0, 0, 255, 255}, {255, 0, 0, 255}, {0, 255, 0, 255}, {0, 255, 255, 255}, {90, 90, 90, 255}} {
		got := video.MPVEpochColor(pixel)
		if i < 4 && got != i || i == 4 && got != -1 {
			t.Fatal(fmt.Sprint(pixel), got)
		}
	}
}
