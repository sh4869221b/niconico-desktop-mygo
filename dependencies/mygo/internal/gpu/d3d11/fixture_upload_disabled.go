//go:build windows && !mygo_ffmpeg_gpu

package d3d11

import "github.com/egoist/mygo/internal/scene"

func countFixtureVideoUpload(*scene.Image, int, int) {}
