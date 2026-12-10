//go:build mygo_frameserver && !mygo_measure58

package scene

import (
	"testing"
	"time"

	"github.com/egoist/mygo/internal/gpu/d3d11/device"
)

func TestStartVideoReadbackProbe(t *testing.T) {
	var observed, control VideoDelivery
	observed.Start(time.Now(), true)
	control.Start(time.Now(), false)
	first, next, disabled := Surface{}, Surface{}, Surface{}
	first.Delivery, next.Delivery, disabled.Delivery = &observed, &observed, &control
	calls := 0
	readback := func([]byte) []byte {
		calls++
		return []byte{0, 0, 0, 255}
	}
	disabled.ProbeStartVideoReadback(true, readback)
	first.ProbeStartVideoReadback(false, readback)
	if calls != 0 {
		t.Fatal("readback probe ran outside initial preparation")
	}
	first.ProbeStartVideoReadback(true, readback)
	next.ProbeStartVideoReadback(true, readback)
	observed.Opened(device.VideoAdapter{LUID: "0x00000000_0x00000001"})
	observed.View(false)
	observed.View(true)
	first.NoteRasterVideoView()
	summary := observed.Summary()
	if calls != 1 || !summary.ProbeRGBA || summary.FirstProbeUS == 0 || summary.FirstSharedUS < summary.FirstProbeUS {
		t.Fatalf("unexpected first readback or shared view: calls=%d summary=%+v", calls, summary)
	}
	if summary.SharedViews != 1 || summary.SharedMisses != 1 || summary.RasterViews != 1 {
		t.Fatalf("unexpected renderer counts: %+v", summary)
	}
}
