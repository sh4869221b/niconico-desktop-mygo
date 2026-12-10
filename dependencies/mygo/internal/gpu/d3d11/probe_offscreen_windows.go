//go:build windows && amd64 && mygo_gstreamer_probe

package d3d11

import (
	"fmt"
	"runtime"

	"github.com/egoist/mygo/internal/gpu/d3d11/device"
	"github.com/egoist/mygo/internal/scene"
)

// RenderProbeOffscreen uses the window renderer and only reads pixels back
// after compositing, so the test can classify the generated frame's color.
func RenderProbeOffscreen(s *scene.Scene, expectedLUID int64) ([]byte, int, device.ProbeAdapter, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hwnd, err := newHiddenWindow(s.Width, s.Height)
	if err != nil {
		return nil, 0, device.ProbeAdapter{}, err
	}
	defer destroyWindow(hwnd)
	r, err := New(hwnd)
	if err != nil {
		return nil, 0, device.ProbeAdapter{}, err
	}
	defer r.Release()
	adapter, err := device.IdentifyProbeAdapter(r.device)
	if err != nil {
		return nil, 0, adapter, err
	}
	if r.Software() || adapter.Software || adapter.LUID == 0 {
		return nil, 0, adapter, fmt.Errorf("GStreamer probe renderer has no hardware D3D11 device")
	}
	if expectedLUID != 0 && adapter.LUID != expectedLUID {
		return nil, 0, adapter, fmt.Errorf("GStreamer probe renderer LUID %#x does not match required LUID %#x", adapter.LUID, expectedLUID)
	}
	if err := r.draw(s); err != nil {
		return nil, 0, adapter, err
	}
	pix, stride, err := r.read()
	return pix, stride, adapter, err
}
