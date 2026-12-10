//go:build mygo_measure58 && mygo_ffmpeg_gpu && (amd64 || arm64)

package main

import (
	"context"
	"os"
	"strconv"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
)

func configureGPUFixture(t *testing.T, backend *nativeBackendSettings, mode string) *gpuFixture {
	t.Helper()
	index := os.Getenv("MYGO_FFMPEG_FIXTURE_GPU_ADAPTER")
	f := &gpuFixture{required: index != ""}
	f.arm = func() {
		ui.ObserveFFmpegFixtureRenderer(func(info string) {
			t.Logf("stage=render-path %s", info)
			f.rendered = true
		})
	}
	if !f.required {
		if mode == "gpu-reject" || mode == "gpu-seek" {
			t.Fatal("set MYGO_FFMPEG_FIXTURE_GPU_ADAPTER")
		}
		return f
	}
	if backend.kind != nativeBackendFFmpeg {
		t.Fatal("set MYGO_FFMPEG_FIXTURE_EXECUTABLE for D3D11VA")
	}
	n, err := strconv.ParseUint(index, 10, 32)
	if err != nil {
		t.Fatal("D3D11VA adapter must be a numeric DXGI ordinal")
	}
	backend.fixture = &nativeBackendFixture{
		name: "FFmpeg D3D11VA / WASAPI",
		open: func(ctx context.Context, input, path string) (*ui.VideoPlayer, error) {
			return video.OpenFFmpegD3D11Fixture(ctx, input, path, uint32(n), func(evidence string) {
				f.proven.Add(1)
				t.Logf("stage=hardware-decode %s", evidence)
			})
		},
	}
	return f
}
