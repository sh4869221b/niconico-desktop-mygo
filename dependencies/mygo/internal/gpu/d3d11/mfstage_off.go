//go:build windows && !mygo_mf_stage_diag

package d3d11

import "github.com/egoist/mygo/mfstage"

type stageRenderer struct{}

func (stageRenderer) recording() *mfstage.Recorder { return nil }

func (*Renderer) stageCapture() *mfstage.Recorder { return nil }
func (r *Renderer) stagePresent(sync, flags uintptr, p *presentParameters) uintptr {
	return presentCall(r.swapChain, sync, flags, p)
}
