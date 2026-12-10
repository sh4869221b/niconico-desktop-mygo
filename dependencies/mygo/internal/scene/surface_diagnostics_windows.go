//go:build mygo_frameserver && !mygo_measure58

package scene

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/internal/gpu/d3d11/device"
)

type videoDiagnostics struct {
	Delivery *VideoDelivery
}

// VideoDelivery counts shared views of one MF playback engine across the
// ring's textures. Multiple draws of the same frame may reuse its view.
type VideoDelivery struct {
	accepted, rejected, raster atomic.Uint64
	started                    time.Time
	probe                      bool
	firstView, firstProbe      atomic.Int64
	probeDuration              atomic.Int64
	probeRGBA                  atomic.Bool
	mu                         sync.Mutex
	adapter                    device.VideoAdapter
	adapterSeen                bool
	adapterChanged             bool
}

type VideoDeliverySummary struct {
	SharedViews     uint64              `json:"shared_views"`
	SharedMisses    uint64              `json:"shared_misses"`
	RendererAdapter device.VideoAdapter `json:"renderer_adapter"`
	RendererChanged bool                `json:"renderer_adapter_changed"`
	RasterViews     uint64              `json:"raster_rgba_views"`
	FirstSharedUS   int64               `json:"first_shared_view_us,omitempty"`
	FirstProbeUS    int64               `json:"first_probe_us,omitempty"`
	ProbeDurationUS int64               `json:"probe_duration_us,omitempty"`
	ProbeRGBA       bool                `json:"probe_rgba"`
}

func (d *VideoDelivery) Start(started time.Time, probe bool) { d.started, d.probe = started, probe }

// ProbeStartVideoReadback runs at most once, only in the isolated fixture.
// It matches the timing tap's placement between receiving and drawing a
// picture; the returned pixels are discarded. Workers may queue the copy.
func (s *Surface) ProbeStartVideoReadback(preparing bool, readback func([]byte) []byte) {
	if !preparing || s == nil || s.Delivery == nil || !s.Delivery.probe || readback == nil {
		return
	}
	d := s.Delivery
	if d.firstProbe.Load() != 0 {
		return
	}
	start := time.Now()
	if d.firstProbe.CompareAndSwap(0, max(1, start.Sub(d.started).Microseconds())) {
		d.probeRGBA.Store(len(readback(nil)) > 0)
		d.probeDuration.Store(max(1, time.Since(start).Microseconds()))
	}
}

func (s *Surface) NoteRasterVideoView() {
	if s != nil && s.Delivery != nil {
		s.Delivery.raster.Add(1)
	}
}

func (d *VideoDelivery) Opened(adapter device.VideoAdapter) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.adapterSeen {
		d.adapter, d.adapterSeen = adapter, true
	} else if d.adapter != adapter {
		d.adapterChanged = true
	}
}

func (d *VideoDelivery) View(ok bool) {
	if ok {
		d.accepted.Add(1)
		if d.firstView.Load() == 0 {
			d.firstView.CompareAndSwap(0, max(1, time.Since(d.started).Microseconds()))
		}
	} else {
		d.rejected.Add(1)
	}
}

func (d *VideoDelivery) Summary() VideoDeliverySummary {
	d.mu.Lock()
	defer d.mu.Unlock()
	return VideoDeliverySummary{
		SharedViews: d.accepted.Load(), SharedMisses: d.rejected.Load(), RasterViews: d.raster.Load(),
		RendererAdapter: d.adapter, RendererChanged: d.adapterChanged,
		FirstSharedUS: d.firstView.Load(), FirstProbeUS: d.firstProbe.Load(),
		ProbeDurationUS: d.probeDuration.Load(), ProbeRGBA: d.probeRGBA.Load(),
	}
}
