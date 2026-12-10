//go:build windows && amd64 && mygo_gstreamer_probe

package main

import (
	"image"

	"github.com/egoist/mygo/ui"
)

func gstProbeTestImage(view *ui.Tester, hardware bool, luid int64) (*image.RGBA, string, int64, error) {
	if hardware {
		return view.GStreamerProbeImage(luid)
	}
	return view.Image(), "", 0, nil
}
