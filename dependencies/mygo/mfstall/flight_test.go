//go:build mygo_mf_stall_observer

package mfstall

import (
	"testing"
	"time"
)

const flightMS = int64(time.Millisecond)

func putFlight(f *flightRecorder, stage Stage, start, end, prior int64) {
	row := flightRow{stage: stage, start: start * flightMS, end: end * flightMS}
	switch stage {
	case flightClock:
		row.clock = FlightClock{PositionMS: end, Confirmed: true}
	case flightWriter:
		row.writer = WriterEvent{Paired: true, StartNS: row.start,
			AtNS: [5]int64{row.start, row.start, row.end, row.end, row.end}}
	}
	f.add(row.end, row, prior*flightMS)
}

func flightFrame(f *flightRecorder, at int64) {
	putFlight(f, flightClock, at, at, 0)
	putFlight(f, Tick, at, at+1, 0)
	putFlight(f, flightWriter, at+1, at+2, 0)
	putFlight(f, View, at, at+3, 0)
	putFlight(f, DanmakuWork, at+3, at+4, 0)
	putFlight(f, Overlay, at+4, at+4, 0)
	putFlight(f, Present, at+5, at+5, 0)
}

func injectedFlight() *flightRecorder {
	f := &flightRecorder{opened: 500 * flightMS}
	for at := int64(600); at <= 1000; at += 16 {
		flightFrame(f, at)
	}
	putFlight(f, Tick, 1010, 1011, 0)
	writer := WriterEvent{Injected: true, Paired: true, Resource: 7, StartNS: 1011 * flightMS,
		AtNS: [5]int64{1012 * flightMS, 1013 * flightMS, 1015 * flightMS, 1215 * flightMS, 1216 * flightMS}}
	f.add(1216*flightMS, flightRow{stage: flightWriter, start: writer.StartNS, end: 1216 * flightMS, writer: writer}, 0)
	putFlight(f, View, 1009, 1218, 0)
	putFlight(f, Overlay, 1219, 1219, 0)
	putFlight(f, Present, 1220, 1221, 1005)
	return f
}

func TestFlightSyntheticInjectedAndUnforced(t *testing.T) {
	f := injectedFlight()
	for at := int64(1224); at <= 1500; at += 16 {
		flightFrame(f, at)
	}
	report := f.report(false)
	w := report.Windows[0]
	if report.Triggers != 1 || !w.Complete || w.Signature != "injected-writer-post-transfer" ||
		w.GapFromNS != 1005*flightMS || w.GapToNS != 1221*flightMS {
		t.Fatalf("wrong context: complete=%v signature=%q problems=%v", w.Complete, w.Signature, w.Problems)
	}
	transferSeen, beforeSeen, afterSeen := false, false, false
	for _, row := range w.Rows {
		transferSeen = transferSeen || row.Writer != nil && row.Writer.Resource == 7 &&
			row.Writer.AtNS[ReleaseEnter]-row.Writer.AtNS[TransferReturn] == 200*flightMS
		beforeSeen = beforeSeen || row.Stage == "mf-tick" && row.EndNS < w.GapFromNS
		afterSeen = afterSeen || row.Stage == "overlay-scene" && row.EndNS > w.GapToNS
	}
	if !transferSeen || !beforeSeen || !afterSeen {
		t.Fatal("wrong timing evidence in retained context")
	}

	// Use the same success-gap callback in the recorder entry path over
	// 12 simulated minutes, including regular ring eviction.
	r := StartGuestFlight()
	if r == nil {
		t.Fatal("observer already active")
	}
	r.phase, r.flight.opened = guestWarm, flightMS
	for at := int64(5000); at <= 725000; at += 16 {
		r.recordPhase(guestWarm, Present, 0, at*flightMS, at*flightMS, 0, false, 0)
	}
	report = r.FinishGuest().Warm.Flight
	if report.Triggers != 0 || report.Omitted != 0 || report.PendingLoss != 0 || len(report.Windows) != 0 {
		t.Fatalf("steady control triggered: %+v", report)
	}
}

func TestFlightMissingAmbiguousAndBufferingRemainUnknown(t *testing.T) {
	for _, scenario := range []string{"incomplete-tail", "buffering-unconfirmed", "overwritten", "unfinished-stage", "competing-stalls", "competing-boundary-stall", "observer-loss", "present-failure"} {
		t.Run(scenario, func(t *testing.T) {
			f := injectedFlight()
			switch scenario {
			case "buffering-unconfirmed":
				f.add(1222*flightMS, flightRow{stage: flightClock, start: 1222 * flightMS, end: 1222 * flightMS,
					clock: FlightClock{Buffering: true}}, 0)
			case "overwritten":
				for range flightRows {
					putFlight(f, Overlay, 1223, 1223, 0)
				}
			case "unfinished-stage":
				f.begin(1050 * flightMS)
			case "competing-stalls", "competing-boundary-stall":
				for i := range f.recent[:f.count] {
					f.recent[i].writer.Injected = false
				}
				from := int64(1030)
				if scenario == "competing-boundary-stall" {
					from = 960
				}
				f.add(1222*flightMS, flightRow{stage: DanmakuWork, start: from * flightMS, end: 1215 * flightMS}, 0)
			case "observer-loss":
				for range len(f.starts) + 1 {
					f.begin(1222 * flightMS)
				}
			case "present-failure":
				f.add(1222*flightMS, flightRow{stage: Present, start: 1100 * flightMS, end: 1150 * flightMS,
					result: 0x087a0001}, 0)
			}
			if scenario != "incomplete-tail" {
				for at := int64(1224); at <= 1500; at += 16 {
					flightFrame(f, at)
				}
			}
			report := f.report(false)
			w := report.Windows[0]
			wantComplete := scenario == "competing-stalls" || scenario == "competing-boundary-stall" ||
				scenario == "buffering-unconfirmed" || scenario == "present-failure"
			if w.Complete != wantComplete || w.Signature != "unknown" {
				t.Fatalf("admitted %s: complete=%v signature=%q problems=%v", scenario, w.Complete, w.Signature, w.Problems)
			}
		})
	}
}

func TestFlightWindowCapAndNoSteadyAllocations(t *testing.T) {
	f := &flightRecorder{opened: flightMS}
	for at := int64(1000); at < 9000; at += 1000 {
		putFlight(f, Present, at, at, at-200)
		flightFrame(f, at+300)
	}
	report := f.report(false)
	if report.Triggers != 8 || report.Omitted != 4 || len(report.Windows) != flightWindows {
		t.Fatalf("wrong window counts: %d %d %d", report.Triggers, report.Omitted, len(report.Windows))
	}
	at := int64(12000)
	if allocations := testing.AllocsPerRun(1000, func() {
		at += 16
		flightFrame(f, at)
	}); allocations != 0 {
		t.Fatalf("steady flight allocation count: %v", allocations)
	}
}

func TestFlightGuestOptInAndSelectedWarmRenderer(t *testing.T) {
	off := StartGuest()
	if off == nil || off.FinishGuest().Warm.Flight != nil {
		t.Fatal("ordinary guest should have no context recorder")
	}
	r := StartGuestFlight()
	if r == nil {
		t.Fatal("observer already active")
	}
	t.Cleanup(func() { r.FinishGuest() })
	NewVideoSurface(1, 2)
	BeginReader(3, 2).End(0)
	BeginPresent(3).End(0)
	FirstPicture(1)
	r.ObservePlayback(WarmStart-time.Second, true, false)
	if r.flight.count != 0 {
		t.Fatal("recorded contexts before the warm window")
	}
	r.ObservePlayback(WarmStart, true, true)
	if BeginPresent(4).r != nil || Begin(Tick, 50).r != nil {
		t.Fatal("admitted an unrelated renderer or MF engine")
	}
	Begin(Tick, 1).End(1)
	BeginPresent(3).End(0)
	if r.flight.count != 3 || !r.flight.recent[0].clock.Buffering || r.flight.recent[1].result != 1 {
		t.Fatal("missing correlated clock, tick, or selected Present")
	}
	r.ObservePlayback(WarmEnd, true, false)
	BeginPresent(3).End(0)
	if r.flight.count != 3 {
		t.Fatal("recorded beyond the warm window")
	}
}

func TestFlightTriggerUsesOnlyConsecutiveSuccessfulPresentReturns(t *testing.T) {
	r := StartGuestFlight()
	if r == nil {
		t.Fatal("observer already active")
	}
	r.phase, r.flight.opened = guestWarm, flightMS
	for _, sample := range []struct {
		at int64
		hr uint32
	}{{1000, 0}, {1099, 0}, {1150, 0x087a0001}, {1199, 0}} {
		r.recordPhase(guestWarm, Present, 0, sample.at*flightMS, sample.at*flightMS, sample.hr, false, 0)
	}
	report := r.FinishGuest().Warm.Flight
	if report.Triggers != 1 || report.Windows[0].GapFromNS != 1099*flightMS ||
		report.Windows[0].GapToNS != 1199*flightMS || report.Windows[0].Signature != "unknown" {
		t.Fatal("expected the 100 ms gap between successful returns, without attribution")
	}
}
