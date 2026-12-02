//go:build mygo_mf_stall_observer

package mfstall

import (
	"sync"
	"testing"
	"time"
)

func TestWriterHoldSplitsNativeCallFromDelay(t *testing.T) {
	r := Start()
	if r == nil {
		t.Fatal("observer already active")
	}
	defer r.Stop()
	// A paired successful acquisition/release and exactly four ordered
	// subintervals, with 200 virtual ms specifically after native return.
	ms := int64(time.Millisecond)
	w := Writer{r: r, seen: (1 << boundaries) - 1, event: WriterEvent{Engine: 7, Resource: 42,
		StartNS: 1 * ms, AtNS: [boundaries]int64{2 * ms, 3 * ms, 6 * ms, 206 * ms, 208 * ms}, Injected: true}}
	w.End()
	w.event.Resource = 43
	w.event.ReleaseHR = 0x80
	w.End()
	w.event.ReleaseHR = 0
	w.event.AtNS[ReleaseEnter] = 4 * ms
	w.End()
	w.event.AtNS[ReleaseEnter] = 206 * ms
	w.event.AcquiredHR = 0x102
	w.seen = 1 << Acquired
	w.End()

	r.record(View, 0, ms, 209*ms, 0)
	r.record(Present, 0, 0, ms, 0)
	r.record(Present, 0, 3*ms, 4*ms, 0x087a0001)
	r.record(Present, 0, 209*ms, 210*ms, 0)
	r.record(Present, 0, 7*ms, 9*ms, 0) // a late completion report
	out := r.Stop()
	if out.WriterAttempts != 4 || out.LongWriterHolds != 1 || out.UnknownWriterHolds != 3 ||
		len(out.Writers) != 4 || !out.Writers[0].Paired || out.Writers[1].Paired || out.Writers[2].Paired || out.Writers[3].Paired ||
		out.Writers[0].AtNS[TransferReturn]-out.Writers[0].AtNS[TransferEnter] != 3*ms ||
		out.Writers[0].AtNS[ReleaseEnter]-out.Writers[0].AtNS[TransferReturn] != 200*ms ||
		out.Stages["dxgi-present"].LongGaps != 1 || out.Stages["dxgi-present"].OutOfOrder != 1 {
		t.Fatalf("wrong stage or ownership evidence: %+v", out)
	}
}

func TestStallRecorderBoundsNotesAndDisarmsOnStop(t *testing.T) {
	r := Start()
	if r == nil {
		t.Fatal("observer already active")
	}
	defer r.Stop()
	for range keptIntervals + 2 {
		w := BeginWriter(1, 1, 0)
		w.At(Acquired, 0x102)
		w.End()
		r.record(Tick, 1, 0, int64(150*time.Millisecond), 0)
	}
	var group sync.WaitGroup
	for range 4 {
		group.Go(func() {
			for range 16 {
				Begin(Overlay, 1).End(0)
			}
		})
	}
	group.Wait()
	late := Begin(Tick, 1)
	out := r.Stop()
	late.End(0)
	Begin(Tick, 1).End(0)
	after := r.Stop()
	if len(out.Events) != keptIntervals || len(out.Writers) != keptIntervals ||
		out.EventOmitted != 2 || out.WriterOmitted != 2 || out.Stages["overlay-scene"].Calls != 64 ||
		out.Stages["mf-tick"] != after.Stages["mf-tick"] || Active() {
		t.Fatal("bounded notes or stopped observer were not respected")
	}
}
