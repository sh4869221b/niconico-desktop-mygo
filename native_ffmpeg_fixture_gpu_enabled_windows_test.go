//go:build mygo_measure58 && mygo_ffmpeg_gpu && (amd64 || arm64)

package main

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
)

func configureGPUFixture(t *testing.T, backend *nativeBackendSettings, mode string) *gpuFixture {
	t.Helper()
	index := os.Getenv("MYGO_FFMPEG_FIXTURE_GPU_ADAPTER")
	pixels := os.Getenv("MYGO_FFMPEG_FIXTURE_PIXELS")
	if pixels != "" && pixels != "bgra" && pixels != "nv12" {
		t.Fatal("fixture pixels must be bgra or nv12")
	}
	proof := os.Getenv("MYGO_FFMPEG_FIXTURE_GPU_PROOF")
	if proof != "" && proof != "first" && proof != "all" {
		t.Fatal("fixture GPU proof must be first or all")
	}
	pipe := os.Getenv("MYGO_FFMPEG_FIXTURE_AUDIO_PIPE")
	if pipe != "" && pipe != "split" {
		t.Fatal("fixture audio pipe must be unset or split")
	}
	sink := os.Getenv("MYGO_FFMPEG_FIXTURE_AUDIO_CLOCK")
	if sink != "" && sink != "simulated" {
		t.Fatal("fixture audio clock must be unset or simulated")
	}
	seekTrim := os.Getenv("MYGO_FFMPEG_FIXTURE_TRIM_BEFORE_READBACK")
	if seekTrim != "" && (seekTrim != "1" || index == "") {
		t.Fatal("trim-before-readback requires an explicit D3D11VA adapter")
	}
	certified := os.Getenv("MYGO_FFMPEG_FIXTURE_CERTIFIED_VIDEO_SEEK") == "1"
	if certified && (pipe != "split" || pixels != "nv12" || (index != "" && seekTrim != "1")) {
		t.Fatal("certified video seek requires split PCM, NV12, and trim-before-readback for D3D11VA")
	}
	f := &gpuFixture{required: index != "", split: pipe == "split"}
	if mode == "transport-quality" && !f.split {
		t.Fatal("transport-quality requires MYGO_FFMPEG_FIXTURE_AUDIO_PIPE=split")
	}
	f.arm = func() {
		ui.ObserveFFmpegFixtureRenderer(func(info string) {
			t.Logf("stage=render-path %s", info)
			f.rendered = true
		})
	}
	if !f.required && (mode == "gpu-reject" || mode == "gpu-seek" || proof != "") {
		t.Fatal("set MYGO_FFMPEG_FIXTURE_GPU_ADAPTER")
	}
	if backend.kind != nativeBackendFFmpeg {
		if f.required || f.split || sink != "" || pixels != "" || mode == "transport-seek" || mode == "boundary-seek" || mode == "transport-quality" || fixtureAVMode(mode) {
			t.Fatal("set MYGO_FFMPEG_FIXTURE_EXECUTABLE for an FFmpeg transport")
		}
		return f
	}

	options := video.FFmpegFixtureOptions{NV12: pixels == "nv12", ProofAll: proof == "all", Stats: new(video.FFmpegFixtureCounters),
		SplitAudio: f.split, SimulatedAudio: sink == "simulated", TrimBeforeReadback: seekTrim == "1"}
	name := ffmpegBackendName
	if f.required {
		n, err := strconv.ParseUint(index, 10, 32)
		if err != nil {
			t.Fatal("D3D11VA adapter must be a numeric DXGI ordinal")
		}
		ordinal := uint32(n)
		options.Adapter = &ordinal
		name = "FFmpeg D3D11VA / WASAPI"
	}
	if options.NV12 {
		name += " (NV12)"
	}
	if f.split {
		name += " / split PCM"
	}
	if pipe == "" {
		pipe = "joint"
	}
	if sink == "" {
		sink = "wasapi"
	}
	t.Logf("stage=audio-configuration pipe=%s endpoint=%s", pipe, sink)
	options.ObserveHardware = func(evidence string) {
		f.proven.Add(1)
		t.Logf("stage=hardware-decode %s", evidence)
	}
	switch os.Getenv("MYGO_FFMPEG_FIXTURE_TRACE") {
	case "1":
		options.ObserveStartup = func(stage string) {
			t.Log(stage)
			if strings.HasPrefix(stage, "stage=video-seek-input ") && strings.Contains(stage, "mode=certified-window") {
				f.acceptWindow.Add(1)
			}
		}
	case "":
	default:
		t.Fatal("fixture trace must be unset or 1")
	}
	f.audioSubmitted = options.Stats.AudioSubmittedFrames
	f.transport = func() string {
		bytes, calls := ui.FFmpegFixtureVideoUploads()
		return fmt.Sprintf("%s d3d11_upload_bytes=%d d3d11_upload_calls=%d", options.Stats.Summary(), bytes, calls)
	}
	var plans sync.Map
	if certified {
		if options.ObserveStartup == nil {
			t.Fatal("certified seek requires the synthetic trace")
		}
		f.registerPlan = func(input string, plan *certifiedVideoSeek) func() {
			plans.Store(input, plan)
			return func() { plans.Delete(input) }
		}
	}
	backend.fixture = &nativeBackendFixture{
		name: name,
		open: func(ctx context.Context, input, path string) (*ui.VideoPlayer, error) {
			session := options
			if cached, ok := plans.Load(input); ok {
				plan := cached.(*certifiedVideoSeek)
				session.VideoSeek = func(ctx context.Context, at time.Duration, origin string) (string, func(), time.Duration) {
					link, close, proof := plan.open(ctx, at, origin)
					if link != "" {
						t.Logf("stage=certified-source-proof at_ms=%d first_pts=%d time_base=%s frames_sha256=%s skipped=%d",
							proof.AtMS, proof.FirstPTS, proof.TimeBase, proof.Frames, proof.Skipped)
					}
					return link, close, proof.timestamp()
				}
			}
			return video.OpenFFmpegFixture(ctx, input, path, session)
		},
	}
	return f
}
