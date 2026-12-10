//go:build windows && mygo_ffmpeg_gpu

package d3d11

import (
	"github.com/egoist/mygo/internal/gpu/d3d11/device"
	"github.com/egoist/mygo/internal/scene"
)

func (r *Renderer) FixtureAdapter() (device.FixtureAdapter, error) {
	return device.FixtureDeviceAdapter(r.dev.device)
}

var fixtureVideoUpload struct {
	image        *scene.Image
	bytes, calls int64
}

func ResetFixtureVideoUploads() {
	fixtureVideoUpload.image = nil
	fixtureVideoUpload.bytes, fixtureVideoUpload.calls = 0, 0
}

func TrackFixtureVideoImage(img *scene.Image) { fixtureVideoUpload.image = img }

func FixtureVideoUploads() (int64, int64) { return fixtureVideoUpload.bytes, fixtureVideoUpload.calls }

func countFixtureVideoUpload(img *scene.Image, bytes, calls int) {
	if img == fixtureVideoUpload.image {
		fixtureVideoUpload.bytes += int64(bytes)
		fixtureVideoUpload.calls += int64(calls)
	}
}
