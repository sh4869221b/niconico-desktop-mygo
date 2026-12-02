//go:build mygo_compare_output && (amd64 || arm64)

package video

import "github.com/egoist/mygo/compareoutput"

type mfOutputTrace struct {
	tick *compareoutput.MFTick
}

func (e *mfEngine) outputVideoTick(hr uintptr, pts int64, startup bool) {
	if startup {
		e.outputStartup("tick", hr)
	}
	if tr := compareoutput.Active(); tr != nil && tr.MF != nil {
		e.output.tick = tr.MF.Poll(e.id, uint32(hr), pts, compareoutput.Tick(), startup)
	}
}

func (e *mfEngine) outputMediaClock() {
	tr := compareoutput.Active()
	if tr == nil || tr.MF == nil || tr.MF.Reason != "" || tr.MF.Clock == nil || tr.MF.Clock.Reason != "" {
		return
	}
	enter := compareoutput.Tick()
	seconds := callGetDouble(e.engine, engineGetCurrentTime)
	returned := compareoutput.Tick()
	tr.MF.SampleClock(e.output.tick, enter, returned, seconds)
}

func (e *mfEngine) outputTransfer(texture uint64, stage string, acquire, transfer, release uintptr) {
	tr := compareoutput.Active()
	if tr == nil {
		return
	}
	if tr.MFStartup != nil && e.start != nil && e.start.phase != startReady {
		s := tr.MFStartup
		s.Observe("transfer-"+stage, 0, compareoutput.Tick)
		switch stage {
		case "copied", "copy-unconfirmed":
			s.Observe("transfer-result", uint32(transfer), compareoutput.Tick)
			s.Observe("keyed-release", uint32(release), compareoutput.Tick)
			fallthrough
		case "texture-acquire-failed":
			s.Observe("keyed-acquire", uint32(acquire), compareoutput.Tick)
		}
	}
	if tr.MF != nil {
		tr.MF.Transfer(e.output.tick, texture, stage, compareoutput.Tick(), uint32(acquire), uint32(transfer), uint32(release))
	}
}

func (e *mfEngine) outputStartup(stage string, value uintptr) {
	if tr := compareoutput.Active(); tr != nil && tr.MFStartup != nil {
		tr.MFStartup.Observe(stage, uint32(value), compareoutput.Tick)
	}
}

func (e *mfEngine) outputStartGate(target, clock float64, pts int64) {
	if tr := compareoutput.Active(); tr != nil && tr.MFStartup != nil {
		tr.MFStartup.Observe("capture-gate", compareoutput.StartupReject(target, clock, pts), compareoutput.Tick)
	}
}

func (e *mfEngine) outputStartEnd(outcome string) {
	if tr := compareoutput.Active(); tr != nil && tr.MFStartup != nil {
		tr.MFStartup.Finish(outcome, compareoutput.Tick)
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
