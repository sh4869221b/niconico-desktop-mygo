//go:build mygo_compare_output && (amd64 || arm64)

package video

import "github.com/egoist/mygo/compareoutput"

type mfOutputTrace struct {
	tick *compareoutput.MFTick
}

func (e *mfEngine) outputVideoTick(hr uintptr, pts int64, startup bool) {
	if tr := compareoutput.Active(); tr != nil && tr.MF != nil {
		e.output.tick = tr.MF.Poll(e.id, uint32(hr), pts, compareoutput.Tick(), startup)
	}
}

func (e *mfEngine) outputTransfer(texture uint64, stage string, acquire, transfer, release uintptr) {
	if tr := compareoutput.Active(); tr != nil && tr.MF != nil {
		tr.MF.Transfer(e.output.tick, texture, stage, compareoutput.Tick(), uint32(acquire), uint32(transfer), uint32(release))
	}
}

func (e *mfEngine) outputTransferResult(texture uint64, acquire, transfer, release uintptr) {
	stage := "copied"
	if acquire != 0 || transfer != 0 || release != 0 {
		stage = "copy-unconfirmed"
	}
	e.outputTransfer(texture, stage, acquire, transfer, release)
}

func (e *mfEngine) closeOutput() {
	if tr := compareoutput.Active(); tr != nil && tr.MF != nil && e.output.tick != nil {
		tr.MF.Close(e.id, compareoutput.Tick())
	}
}
