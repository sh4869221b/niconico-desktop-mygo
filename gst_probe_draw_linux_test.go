//go:build linux && !android && (amd64 || arm64) && mygo_gstreamer_probe

package main

import (
	"errors"
	"image"

	"github.com/egoist/mygo/ui"
)

func gstProbeTestImage(view *ui.Tester, hardware bool, _ int64) (*image.RGBA, string, int64, error) {
	if hardware {
		return nil, "", 0, errors.New("GStreamer D3D11 probe renderer requires Windows")
	}
	return view.Image(), "", 0, nil
}
