//go:build mygo_measure58 && !mygo_ffmpeg_gpu && (amd64 || arm64)

package main

import (
	"os"
	"testing"
)

func configureGPUFixture(t *testing.T, _ *nativeBackendSettings, mode string) *gpuFixture {
	t.Helper()
	if os.Getenv("MYGO_FFMPEG_FIXTURE_GPU_ADAPTER") != "" || os.Getenv("MYGO_FFMPEG_FIXTURE_PIXELS") != "" || os.Getenv("MYGO_FFMPEG_FIXTURE_GPU_PROOF") != "" ||
		os.Getenv("MYGO_FFMPEG_FIXTURE_AUDIO_PIPE") != "" || os.Getenv("MYGO_FFMPEG_FIXTURE_AUDIO_CLOCK") != "" || os.Getenv("MYGO_FFMPEG_FIXTURE_TRIM_BEFORE_READBACK") != "" ||
		mode == "gpu-reject" || mode == "gpu-seek" || mode == "transport-seek" || mode == "boundary-seek" || mode == "transport-quality" {
		t.Fatal("build with mygo_ffmpeg_gpu to use the D3D11VA fixture")
	}
	return nil
}
