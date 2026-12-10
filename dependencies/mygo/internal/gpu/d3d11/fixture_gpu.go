//go:build windows && mygo_ffmpeg_gpu

package d3d11

import "github.com/egoist/mygo/internal/gpu/d3d11/device"

func (r *Renderer) FixtureAdapter() (device.FixtureAdapter, error) {
	return device.FixtureDeviceAdapter(r.dev.device)
}
