//go:build mygo_ffmpeg_gpu

package ui

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/internal/gpu/d3d11"
	"github.com/egoist/mygo/internal/gpu/d3d11/device"
	"github.com/egoist/mygo/internal/media"
	"github.com/egoist/mygo/internal/scene"
)

var ffmpegFixtureVideo struct {
	observe            func(string)
	bitmap             *Bitmap
	memory, lastMemory string
	renderer           gpuRenderer
}

// ObserveFFmpegFixtureRenderer reports the renderer when the fixture's
// picture reaches it. It is installed only by a tagged synthetic test.
func ObserveFFmpegFixtureRenderer(observe func(string)) {
	d3d11.ResetFixtureVideoUploads()
	ffmpegFixtureVideo.observe = observe
	ffmpegFixtureVideo.bitmap = nil
	ffmpegFixtureVideo.renderer = nil
	ffmpegFixtureVideo.memory, ffmpegFixtureVideo.lastMemory = "", ""
}

func observeFFmpegFixturePicture(b *Bitmap, pic media.Picture) {
	if ffmpegFixtureVideo.observe == nil {
		return
	}
	ffmpegFixtureVideo.bitmap = b
	d3d11.TrackFixtureVideoImage(b.img)
	ffmpegFixtureVideo.memory = "cpu-bgra"
	if pic.Surface != nil {
		if pic.Surface.Native != 0 {
			ffmpegFixtureVideo.memory = "d3d11-shared-texture"
		} else if pic.Surface.Format == scene.SurfaceNV12 {
			ffmpegFixtureVideo.memory = "cpu-nv12"
		}
	}
}

func observeFFmpegFixtureRenderer(h *windowHost, s *scene.Scene) {
	f := &ffmpegFixtureVideo
	if f.observe == nil || f.bitmap == nil || h.surfaceOccluded() ||
		(h.gpu == f.renderer && f.memory == f.lastMemory) {
		return
	}
	for _, op := range s.Ops {
		if op.Image == nil || op.Rect.W <= 0 || op.Rect.H <= 0 ||
			(op.Image != f.bitmap.img && !slices.Contains(f.bitmap.levels, op.Image)) {
			continue
		}
		f.renderer, f.lastMemory = h.gpu, f.memory
		path := "cpu-raster"
		deviceInfo := ""
		if h.gpu != nil {
			warp := software(h.gpu)
			path = "d3d11-adapter-unverified"
			if warp {
				path = "d3d11-warp"
			}
			if r, ok := h.gpu.(interface {
				FixtureAdapter() (device.FixtureAdapter, error)
			}); ok {
				if a, err := r.FixtureAdapter(); err == nil {
					deviceInfo = fmt.Sprintf(" render_vendor_device=%04x:%04x render_luid=%016x render_name=%q", a.Vendor, a.Device, a.LUID, a.Name)
					if !warp {
						path = "d3d11-hardware"
						if a.Software {
							path = "d3d11-software-adapter"
						}
					}
				}
			}
		}
		f.observe(fmt.Sprintf("render_path=%s renderer_input=%s%s", path, f.memory, deviceInfo))
		return
	}
}

func FFmpegFixtureVideoUploads() (int64, int64) { return d3d11.FixtureVideoUploads() }
