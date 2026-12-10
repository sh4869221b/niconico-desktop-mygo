//go:build !windows || !mygo_ffmpeg_gpu

package ui

import (
	"github.com/egoist/mygo/internal/media"
	"github.com/egoist/mygo/internal/scene"
)

func observeFFmpegFixturePicture(*Bitmap, media.Picture)     {}
func observeFFmpegFixtureRenderer(*windowHost, *scene.Scene) {}
