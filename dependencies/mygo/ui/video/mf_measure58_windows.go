//go:build mygo_measure58 && (amd64 || arm64)

package video

import "time"

func traceMeasure58Seek(target time.Duration, result uintptr) {
	if measure58Trace != nil {
		measure58Trace(map[string]any{"event": "mf-seek", "target_ns": target.Nanoseconds(), "hresult": uint32(result)})
	}
}

func (e *mfEngine) recordMeasure58StepCompleted() { enqueueMeasure58Completion(e.id) }

func (e *mfEngine) traceMeasure58Frame(tick uintptr, pts int64, transferred bool, decision mfStepDecision, stamp measure58Stamp, step uintptr) {
	if measure58Trace == nil {
		return
	}
	drainMeasure58Completions()
	e.mu.Lock()
	seekEvents := e.seekEvents
	e.mu.Unlock()
	decisions := [...]string{
		stepNotLanded: "not_landed", stepStillSeeking: "still_seeking", stepFreshPicture: "fresh_picture",
		stepNoSentinel: "no_sentinel", stepNoExtension: "no_extension", stepNotPaused: "not_paused", stepCalled: "step_called",
		stepSuppressed: "step_suppressed",
	}
	fields := map[string]any{
		"event": "mf-frame", "engine_id": e.id, "tick_hresult": uint32(tick), "transferred": transferred,
		"seeked_events": seekEvents, "landing_hint": decision != stepNotLanded, "landing_step_decision": decisions[decision],
		"seeking": nil, "sentinel_pts": nil, "has_extension": nil, "paused_at_step_check": nil,
	}
	if decision == stepStillSeeking {
		fields["seeking"] = true
	} else if decision >= stepNoSentinel {
		fields["seeking"] = false
		fields["sentinel_pts"] = decision != stepNoSentinel
	}
	if decision >= stepNoExtension {
		fields["has_extension"] = decision != stepNoExtension
	}
	if decision >= stepNotPaused {
		fields["paused_at_step_check"] = decision >= stepCalled
	}
	if tick == 0 {
		fields["pts_100ns"] = pts
	}
	if decision == stepCalled {
		fields["step_hresult"] = uint32(step)
		fields["step_call_sequence"] = stamp.sequence
		fields["step_call_utc_ns"] = stamp.utcNS
	}
	measure58Trace(fields)
}
