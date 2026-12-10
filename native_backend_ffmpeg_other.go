//go:build !windows || (!amd64 && !arm64)

package main

import (
	"context"
	"errors"

	"github.com/egoist/mygo/ui"
)

const nativeFFmpegSupported = false

func checkNativeFFmpeg(string) error {
	return errors.New("FFmpeg / WASAPI はこの環境では使用できません。")
}

func openNativeFFmpeg(context.Context, string, string) (*ui.VideoPlayer, error) {
	return nil, checkNativeFFmpeg("")
}

func waitNativeFFmpegCleanup() bool { return true }
