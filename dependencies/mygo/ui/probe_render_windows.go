//go:build windows && amd64 && mygo_gstreamer_probe

package ui

import (
	"errors"
	"image"

	"github.com/egoist/mygo/internal/gpu/d3d11"
)

// GStreamerProbeImage draws the actual test view with MyGo's window GPU
// renderer. Its pixels are synthetic and used in memory by the caller.
func (t *Tester) GStreamerProbeImage(expectedLUID int64) (*image.RGBA, string, int64, error) {
	s := t.h.last
	if s == nil {
		return nil, "", 0, errors.New("GStreamer probe has no scene to draw")
	}
	pix, stride, adapter, err := d3d11.RenderProbeOffscreen(s, expectedLUID)
	if err != nil {
		return nil, adapter.Name, adapter.LUID, err
	}
	for y := range s.Height {
		row := pix[y*stride : y*stride+s.Width*4]
		for x := 0; x < len(row); x += 4 {
			row[x], row[x+2] = row[x+2], row[x]
		}
	}
	return &image.RGBA{Pix: pix, Stride: stride, Rect: image.Rect(0, 0, s.Width, s.Height)}, adapter.Name, adapter.LUID, nil
}
