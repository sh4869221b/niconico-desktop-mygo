//go:build mygo_experiment_mpv

package video

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/egoist/mygo/internal/gpu/d3d11/device"
)

// The same client/target functions used by the GUI run on a real D3D11 device
// without needing a desktop or audio endpoint. Only this test permits WARP.
func TestOfficialD3D11Texture(t *testing.T) {
	dll := os.Getenv("MYGO_LIBMPV_DLL")
	if dll == "" {
		t.Skip("requires pinned Windows LGPL DLL")
	}
	file := filepath.Join(t.TempDir(), "two-colours.mp4")
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	err := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-loglevel", "error", "-filter_threads", "1", "-f", "lavfi", "-i", "color=red:s=160x90:r=15",
		"-vf", "drawbox=x=0:y=0:w=24:h=24:c=blue:t=fill:enable='gte(t,2)'", "-t", "5", "-c:v", "libx264", "-threads", "1", file).Run()
	if err != nil {
		t.Fatal(err)
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	a, err := loadMPV(dll)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.FreeLibrary(a.dll)
	e := &mpvEngine{api: a, renderWake: make(chan struct{}, 1), id: uintptr(mpvID.Add(1))}
	var warp bool
	e.dev, e.ctx, warp, err = device.New()
	if err != nil {
		t.Fatal(err)
	}
	defer free(&e.dev)
	defer free(&e.ctx)
	device.ProtectContext(e.dev)
	if err := e.initClient("no", "null"); err != nil {
		if e.handle != 0 {
			mpvCall(a.terminate, e.handle)
		}
		t.Fatal(err)
	}
	defer mpvCall(a.terminate, e.handle)
	if err := e.createRenderContext(); err != nil {
		t.Fatal(err)
	}
	defer mpvCall(a.renderFree, e.render)
	mpvClients.Store(e.id, e)
	defer mpvClients.Delete(e.id)
	mpvCall(a.renderWakeup, e.render, mpvRenderWake(), e.id)
	defer mpvCall(a.renderWakeup, e.render, 0, 0)
	if err := e.observe(); err != nil {
		t.Fatal(err)
	}
	desc := texture2DDesc{Width: 160, Height: 90, MipLevels: 1, ArraySize: 1, Format: 87, SampleCount: 1, BindFlags: 0x28}
	f := sharedFrame{w: 160, h: 90}
	if failed(call(e.dev, devCreateTexture2D, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&f.tex)))) {
		t.Fatal("create render target")
	}
	defer free(&f.tex)
	e.command("loadfile", file)
	e.Play()
	end := time.Now().Add(12 * time.Second)
	writes := 0
	for time.Now().Before(end) {
		for {
			ev := (*mpvEvent)(cptr(mpvCall(a.waitEvent, e.handle, 0)))
			if ev.id == mpvEventNone {
				break
			}
			e.handleEvent(ev)
		}
		if e.err != nil {
			t.Fatal(e.err)
		}
		select {
		case <-e.renderWake:
			if mpvCall(a.renderUpdate, e.render)&mpvRenderUpdateFrame != 0 {
				if err := mpvCheck("offscreen render", e.renderTarget(f.tex)); err != nil {
					t.Fatal(err)
				}
				writes++
				e.probeFixtureMarker(&f, false)
			}
		case <-time.After(5 * time.Millisecond):
		}
		if e.stats.MarkerRed && e.stats.MarkerBlue {
			t.Logf("D3D11 WARP=%t, writes=%d, red=true blue=true, video=%s, software decode", warp, writes, e.stats.VideoOut)
			if e.stats.VideoOut != "libmpv" || writes < 2 {
				t.Fatal("missing native render evidence")
			}
			return
		}
	}
	t.Fatalf("marker timeout WARP=%t writes=%d pos=%v red=%t blue=%t source=%dx%d", warp, writes, e.stats.Position, e.stats.MarkerRed, e.stats.MarkerBlue, e.stats.SourceWidth, e.stats.SourceHeight)
}

func TestMPVFixtureFallingBackAcrossUnavailable(t *testing.T) {
	var e mpvEngine
	dst, last := &e.decode.HWDec, &e.lastAvailable.HWDec
	e.decodeValue(dst, last, "d3d11va")
	e.decodeValue(dst, last, "")
	if *dst != "" || *last != "d3d11va" || e.stats.GPU.DecodeChanged {
		t.Fatal("unavailable property incorrectly became a decoded frame")
	}
	e.decodeValue(dst, last, "no")
	e.decodeValue(dst, last, "d3d11va")
	if !e.stats.GPU.DecodeChanged {
		t.Fatal("temporary software decoder fallback was hidden")
	}
}
