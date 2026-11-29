//go:build mygo_measure58

package video

import "testing"

func TestMeasure58FlushesCallbackWithoutCallingSinkFromWorker(t *testing.T) {
	enqueueMeasure58Completion(100) // Before F8.
	var events []map[string]any
	SetMeasure58Trace(func(event map[string]any) { events = append(events, event) })
	t.Cleanup(func() { SetMeasure58Trace(nil) })
	call := stampMeasure58Event()
	done := make(chan struct{})
	go func() {
		enqueueMeasure58Completion(101)
		enqueueMeasure58Notice(101, "seeked", true)
		close(done)
	}()
	<-done
	if len(events) != 0 {
		t.Fatal("the Media Foundation worker called the trace sink")
	}
	SetMeasure58Trace(nil) // F9 can end the trial before another Frame.
	if len(events) != 2 || events[0]["event"] != "mf-step-completed" || events[0]["engine_id"] != uint64(101) {
		t.Fatalf("did not flush the callback recorded within the trial: %v", events)
	}
	if events[0]["trace_sequence"] != call.sequence+1 || events[0]["utc_ns"] == int64(0) {
		t.Fatalf("callback lacked a sequence and timestamp: %v", events[0])
	}
	if events[1]["event"] != "mf-notice" || events[1]["notice"] != "seeked" || events[1]["has_wake"] != true ||
		events[1]["trace_sequence"] != call.sequence+2 {
		t.Fatalf("did not flush the native wake notice in order: %v", events[1])
	}
}
