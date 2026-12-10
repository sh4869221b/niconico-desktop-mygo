//go:build (amd64 || arm64) && (!mygo_frameserver || mygo_measure58)

package video

import (
	"github.com/egoist/mygo/internal/gpu/d3d11/device"
	"github.com/egoist/mygo/internal/scene"
)

type mfGPUExperiment struct{}

func (*mfFrameExperiment) openVideoDevice(_ uint64) (uintptr, uintptr, error) {
	d, c, _, err := device.NewForVideo()
	return d, c, err
}

func (*mfFrameExperiment) observeDelivery(*scene.Surface)  {}
func (*mfFrameExperiment) observeReadback(mfReadbackStage) {}
func (*mfFrameExperiment) observeGPUStart(mfGPUStartStage) {}
