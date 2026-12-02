//go:build mygo_ffmpeg && (amd64 || arm64)

package main

import (
	"os"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
)

func init() {
	if os.Getenv("NICONICO_MYGO_BACKEND") == "ffmpeg-wasapi" {
		nativeVideoBackend = experimentalNativeBackend
		mygo.App.OnQuit(video.WaitFFmpegWASAPICleanup)
		openNativeVideo = func(input string) (*ui.VideoPlayer, error) {
			return video.OpenFFmpegWASAPI(input, os.Getenv("NICONICO_FFMPEG_DIR"))
		}
	}
}
