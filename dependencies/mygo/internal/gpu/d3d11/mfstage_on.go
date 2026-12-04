//go:build windows && mygo_mf_stage_diag

package d3d11

import (
	"github.com/egoist/mygo/mfstage"
	"syscall"
)

var stageGetAncestor = syscall.NewLazyDLL("user32.dll").NewProc("GetAncestor")

type stageRenderer struct {
	rec  *mfstage.Recorder
	seen *mfstage.Recorder
}

func (s stageRenderer) recording() *mfstage.Recorder { return s.rec }

func (r *Renderer) stageCapture() *mfstage.Recorder {
	rec := mfstage.Current()
	if r.stage.seen != rec {
		r.stage.seen, r.stage.rec = rec, nil
		if rec != nil {
			root, _, _ := stageGetAncestor.Call(r.hwnd, 2)
			if rec.BindRenderer(root) {
				r.stage.rec = rec
			}
		}
	}
	return r.stage.rec
}
func (r *Renderer) stagePresent(sync, flags uintptr, p *presentParameters) uintptr {
	span := r.stageCapture().Begin(mfstage.Present)
	hr := presentCall(r.swapChain, sync, flags, p)
	span.End(hr)
	return hr
}
