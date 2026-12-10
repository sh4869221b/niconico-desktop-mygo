//go:build (amd64 || arm64) && mygo_frameserver && !mygo_measure58

package video

import (
	"fmt"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/internal/gpu/d3d11/device"
	"github.com/egoist/mygo/internal/scene"
)

type mfGPUExperiment struct {
	gpuMode  string
	gpuProbe bool
	gpu      *FrameServerGPUTrace
}

// FrameServerGPUTrace is the application's evidence about the device it
// assigned to MF and how frames reached the renderer. Decoder evidence
// comes from a separate Windows trace of actual decode work.
type FrameServerGPUTrace struct {
	adapter       device.VideoAdapter
	deviceStatus  string
	delivery      scene.VideoDelivery
	readbacks     [readbackStages]atomic.Uint64
	started       time.Time
	firstReadback [readbackStages]atomic.Int64
	startup       [gpuStartStages]atomic.Int64
}

type FrameServerGPUSummary struct {
	MFDevice    device.VideoAdapter `json:"mf_device"`
	DeviceState string              `json:"device_status"`
	scene.VideoDeliverySummary
	ReadbackRequests uint64 `json:"readback_requests"`
	StagingCopies    uint64 `json:"staging_copies"`
	ReadbackRGBA     uint64 `json:"readback_rgba"`
	FirstReadbackUS  int64  `json:"first_readback_request_us,omitempty"`
	FirstCopyUS      int64  `json:"first_staging_copy_us,omitempty"`
	FirstRGBAUS      int64  `json:"first_readback_rgba_us,omitempty"`
	FirstPictureUS   int64  `json:"first_picture_us,omitempty"`
	StartReleasedUS  int64  `json:"startup_released_us,omitempty"`
}

func (p *FrameServerGPUTrace) Summary() FrameServerGPUSummary {
	return FrameServerGPUSummary{
		MFDevice: p.adapter, DeviceState: p.deviceStatus, VideoDeliverySummary: p.delivery.Summary(),
		ReadbackRequests: p.readbacks[readbackRequested].Load(), StagingCopies: p.readbacks[readbackCopied].Load(),
		ReadbackRGBA:    p.readbacks[readbackRGBA].Load(),
		FirstReadbackUS: p.firstReadback[readbackRequested].Load(), FirstCopyUS: p.firstReadback[readbackCopied].Load(),
		FirstRGBAUS: p.firstReadback[readbackRGBA].Load(), FirstPictureUS: p.startup[gpuStartPicture].Load(),
		StartReleasedUS: p.startup[gpuStartReleased].Load(),
	}
}

func (x *mfFrameExperiment) openVideoDevice(id uint64) (uintptr, uintptr, error) {
	if x == nil || x.gpuMode == "" {
		d, c, _, err := device.NewForVideo()
		return d, c, err
	}
	p := &FrameServerGPUTrace{deviceStatus: "ready", started: time.Now()}
	p.delivery.Start(p.started, x.gpuProbe)
	create := device.NewForVideo
	if x.gpuMode == "required" {
		create = device.NewForVideoOnGPU
	}
	d, c, sw, err := create()
	if err != nil {
		p.deviceStatus = "device_unavailable"
		if x.gpuMode == "required" {
			err = fmt.Errorf("GPU required: no hardware D3D11 device with video support: %w", err)
		}
	} else {
		p.adapter = device.VideoAdapterOf(d, sw)
	}
	x.gpu = p
	if trace := frameServerTrace.Load(); trace != nil {
		(*trace)(FrameServerEvent{EngineID: id, GPU: p})
	}
	return d, c, err
}

func (x *mfFrameExperiment) observeDelivery(s *scene.Surface) {
	if x != nil && x.gpu != nil {
		s.Delivery = &x.gpu.delivery
	}
}

func (x *mfFrameExperiment) observeReadback(stage mfReadbackStage) {
	if x != nil && x.gpu != nil {
		x.gpu.readbacks[stage].Add(1)
		x.gpu.markFirst(&x.gpu.firstReadback[stage])
	}
}

func (x *mfFrameExperiment) observeGPUStart(stage mfGPUStartStage) {
	if x != nil && x.gpu != nil {
		x.gpu.markFirst(&x.gpu.startup[stage])
	}
}

func (p *FrameServerGPUTrace) markFirst(mark *atomic.Int64) {
	if mark.Load() == 0 {
		mark.CompareAndSwap(0, max(1, time.Since(p.started).Microseconds()))
	}
}
