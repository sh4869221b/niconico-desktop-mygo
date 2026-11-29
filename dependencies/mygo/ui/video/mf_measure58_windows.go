//go:build mygo_measure58 && (amd64 || arm64)

package video

import "time"

// Only the UI thread reads this counter. It identifies our latest request,
// since Media Foundation does not attach that ID to frames or callbacks.
type measure58SeekState struct{ issued uint64 }

func (e *mfEngine) beginMeasure58Seek() measure58Stamp {
	e.measure58.issued++
	return stampMeasure58Event()
}

func (e *mfEngine) traceMeasure58Seek(target time.Duration, started measure58Stamp, result uintptr) {
	if measure58Trace != nil {
		returned := stampMeasure58Event()
		measure58Trace(map[string]any{"event": "mf-seek", "target_ns": target.Nanoseconds(), "hresult": uint32(result),
			"engine_id": e.id, "issued_seek": e.measure58.issued, "trace_sequence": started.sequence, "utc_ns": started.utcNS,
			"paused_wake_armed":       !e.pausedSeek.until.IsZero(),
			"returned_trace_sequence": returned.sequence, "returned_utc_ns": returned.utcNS})
	}
}

func (e *mfEngine) recordMeasure58StepCompleted() { enqueueMeasure58Completion(e.id) }

func (e *mfEngine) traceMeasure58PausedSeekPoll() {
	if measure58Trace != nil {
		measure58Trace(map[string]any{"event": "mf-paused-seek-poll", "engine_id": e.id, "issued_seek": e.measure58.issued})
	}
}

func (e *mfEngine) recordMeasure58WakeEvent(event uint32, hasWake bool) {
	var notice string
	switch event {
	case eventSeeked:
		notice = "seeked"
	case eventCanPlay:
		notice = "can-play"
	case eventLoadedData:
		notice = "loaded-data"
	case eventFirstFrameReady:
		notice = "first-frame-ready"
	case 1006: // MF_MEDIA_ENGINE_EVENT_BUFFERINGENDED
		notice = "buffering-ended"
	case 15: // MF_MEDIA_ENGINE_EVENT_CANPLAYTHROUGH
		notice = "can-play-through"
	case eventPlaying:
		notice = "playing"
	case eventWaiting:
		notice = "waiting"
	default:
		return
	}
	enqueueMeasure58Notice(e.id, notice, hasWake)
}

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
		"issued_seek":   e.measure58.issued,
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
