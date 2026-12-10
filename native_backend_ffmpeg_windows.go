//go:build amd64 || arm64

package main

import (
	"context"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
)

const nativeFFmpegSupported = true

func checkNativeFFmpeg(executable string) error { return video.FFmpegWASAPIInstalled(executable) }

func openNativeFFmpeg(ctx context.Context, input, executable string) (*ui.VideoPlayer, error) {
	return video.OpenFFmpegWASAPI(ctx, input, executable)
}

func waitNativeFFmpegCleanup() bool { return video.WaitFFmpegWASAPICleanup() }
