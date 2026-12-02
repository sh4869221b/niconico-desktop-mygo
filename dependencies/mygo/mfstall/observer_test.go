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

func TestGuestObserverBindsOnlyPlayerAndSeparatesPhases(t *testing.T) {
	r := StartGuest()
	if r == nil {
		t.Fatal("observer already active")
	}
	defer r.FinishGuest()
	const catalog, player, wrong, resource = 77777777, 88888888, 99999999, 42
	BeginPresent(catalog).End(0)
	NewVideoSurface(1, resource)
	BeginReader(player, resource).End(0)
	BeginPresent(player).End(0)
	FirstPicture(1)
	BeginPresent(catalog).End(0)
	BeginPresent(player).End(0)
	r.ObserveClock(WarmStart-time.Second, true)
	r.ObserveClock(WarmStart, false)
	crossing := BeginPresent(player)
	r.ObserveClock(WarmStart, true)
	crossing.End(0)
	BeginPresent(player).End(0)
	BeginPresent(wrong).End(0)
	r.ObserveClock(WarmStart+time.Second, true)
	r.ObserveClock(WarmEnd, true)
	BeginPresent(player).End(0)
	result := r.FinishGuest()
	if !result.RendererIdentified || result.ScopeIncomplete ||
		result.Startup.Stages["first-presented"].Calls != 1 || result.Startup.Stages["dxgi-present"].SOK != 1 ||
		result.LeadIn.Stages["dxgi-present"].SOK != 1 ||
		result.LeadIn.BoundaryExcluded != 1 || result.Warm.Stages["dxgi-present"].SOK != 1 ||
		result.Warm.Clock.Confirmed != 2 || result.Warm.Clock.Advances != 1 ||
		result.WarmEntry.PositionMS != WarmStart.Milliseconds() || result.WarmExit.PositionMS != WarmEnd.Milliseconds() {
		t.Fatalf("misattributed phase or renderer: %+v", result)
	}
}

func TestGuestObserverRejectsSharedResourceAcrossRenderers(t *testing.T) {
	r := StartGuest()
	if r == nil {
		t.Fatal("observer already active")
	}
	defer r.FinishGuest()
	NewVideoSurface(1, 1)
	BeginReader(10, 1).End(0)
	BeginReader(20, 1).End(0)
	BeginPresent(20).End(0)
	report := r.FinishGuest()
	if !report.ScopeIncomplete || report.Startup.Stages["renderer-read-key"].Calls != 1 ||
		report.Startup.Stages["dxgi-present"].Calls != 0 {
		t.Fatal("ambiguous renderer evidence was admitted")
	}
}

func TestGuestObserverKeepsUnfinishedWarmPresentUnknown(t *testing.T) {
	r := StartGuest()
	if r == nil {
		t.Fatal("observer already active")
	}
	defer r.FinishGuest()
	NewVideoSurface(1, 1)
	BeginReader(12, 1).End(0)
	FirstPicture(1)
	r.ObserveClock(WarmStart, true)
	present := BeginPresent(12)
	r.ObserveClock(WarmEnd, true)
	report := r.FinishGuest()
	present.End(0)
	if report.Warm.InFlight != 1 || report.Warm.Stages["dxgi-present"].SOK != 0 {
		t.Fatal("in-flight Present was treated as completion")
	}
}
