//go:build mygo_measure58

package video

import (
	"sync"
	"time"
)

// The sink and its JSON encoder stay on the UI thread. The Media Foundation
// callback only queues a timestamp and sequence while a trial is active.
var measure58Trace func(map[string]any)

// SetMeasure58SuppressPausedStep selects the HLS benchmark's comparison arm.
// Set it on the UI thread before opening the player.
func SetMeasure58SuppressPausedStep(skip bool) { measure58SuppressPausedStep = skip }

var measure58SuppressPausedStep bool

func skipMeasure58PausedStep() bool { return measure58SuppressPausedStep }

// SetMeasure58DisablePausedSeekWake keeps control runs on ordinary redraws.
func SetMeasure58DisablePausedSeekWake(disable bool) { measure58DisablePausedSeekWake = disable }

var measure58DisablePausedSeekWake bool

func skipMeasure58PausedSeekWake() bool { return measure58DisablePausedSeekWake }

var measure58Steps struct {
	sync.Mutex
	active   bool
	sequence uint64
	pending  []measure58Completion
	dropped  int
}

type measure58Stamp struct {
	sequence uint64
	utcNS    int64
}

type measure58Completion struct {
	measure58Stamp
	engine uint64
	kind   string
	wake   bool
}

// SetMeasure58Trace registers the optional HLS benchmark sink on the UI
// thread. Stopping flushes callbacks already captured in the current trial.
func SetMeasure58Trace(trace func(map[string]any)) {
	measure58Steps.Lock()
	measure58Steps.active = trace != nil
	pending, dropped := takeMeasure58CompletionsLocked()
	measure58Steps.Unlock()
	emitMeasure58Completions(pending, dropped)
	measure58Trace = trace
}

func stampMeasure58Event() measure58Stamp {
	measure58Steps.Lock()
	defer measure58Steps.Unlock()
	if !measure58Steps.active {
		return measure58Stamp{}
	}
	return nextMeasure58StampLocked()
}

func traceMeasure58Playback(engine uint64, command string, started measure58Stamp, result uintptr) {
	if measure58Trace != nil && started.sequence != 0 {
		returned := stampMeasure58Event()
		measure58Trace(map[string]any{"event": "mf-playback-command", "command": command, "engine_id": engine,
			"trace_sequence": started.sequence, "utc_ns": started.utcNS, "hresult": uint32(result),
			"returned_trace_sequence": returned.sequence, "returned_utc_ns": returned.utcNS})
	}
}

func nextMeasure58StampLocked() measure58Stamp {
	measure58Steps.sequence++
	return measure58Stamp{measure58Steps.sequence, time.Now().UnixNano()}
}

func enqueueMeasure58Completion(engine uint64) {
	enqueueMeasure58Notice(engine, "", false)
}

func enqueueMeasure58Notice(engine uint64, kind string, wake bool) {
	measure58Steps.Lock()
	defer measure58Steps.Unlock()
	if !measure58Steps.active {
		return
	}
	const maxPending = 64
	if len(measure58Steps.pending) == maxPending {
		measure58Steps.dropped++
		return
	}
	measure58Steps.pending = append(measure58Steps.pending, measure58Completion{nextMeasure58StampLocked(), engine, kind, wake})
}

func drainMeasure58Completions() {
	measure58Steps.Lock()
	pending, dropped := takeMeasure58CompletionsLocked()
	measure58Steps.Unlock()
	emitMeasure58Completions(pending, dropped)
}

func takeMeasure58CompletionsLocked() ([]measure58Completion, int) {
	pending, dropped := measure58Steps.pending, measure58Steps.dropped
	measure58Steps.pending, measure58Steps.dropped = nil, 0
	return pending, dropped
}

func emitMeasure58Completions(pending []measure58Completion, dropped int) {
	if measure58Trace == nil {
		return
	}
	for _, completion := range pending {
		row := map[string]any{
			"event": "mf-step-completed", "engine_id": completion.engine,
			"trace_sequence": completion.sequence, "utc_ns": completion.utcNS,
		}
		if completion.kind != "" {
			row["event"], row["notice"], row["has_wake"] = "mf-notice", completion.kind, completion.wake
		}
		measure58Trace(row)
	}
	if dropped != 0 {
		measure58Trace(map[string]any{"event": "mf-step-trace-overflow", "dropped": dropped})
	}
}
