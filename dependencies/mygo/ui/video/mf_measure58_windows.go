//go:build mygo_measure58 && (amd64 || arm64)

package video

import "time"

func traceMeasure58Seek(target time.Duration, result uintptr) {
	if measure58Trace != nil {
		measure58Trace(map[string]any{"event": "mf-seek", "target_ns": target.Nanoseconds(), "hresult": uint32(result)})
	}
}

func (e *mfEngine) traceMeasure58Frame(tick uintptr, pts int64, transferred, landed, stepped bool, step uintptr) {
	if measure58Trace == nil {
		return
	}
	e.mu.Lock()
	seekEvents := e.seekEvents
	e.mu.Unlock()
	fields := map[string]any{
		"event": "mf-frame", "tick_hresult": uint32(tick), "transferred": transferred,
		"seeked_events": seekEvents, "seeking": call(e.engine, engineIsSeeking) != 0,
		"landing_hint": landed,
	}
	if tick == 0 {
		fields["pts_100ns"] = pts
	}
	if stepped {
		fields["step_hresult"] = uint32(step)
	}
	measure58Trace(fields)
}
