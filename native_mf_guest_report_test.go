//go:build mygo_compare_native_ui && mygo_mf_stall_observer && !mygo_mf_stall_fixture

package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/mfstall"
)

func TestGuestWarmSignatureRequiresSameWindowUniqueBoundary(t *testing.T) {
	ms := int64(time.Millisecond)
	effects := guestEffects{Samples: 2, ClientDIP: [2]float32{1044, 661}}
	guest := mfstall.GuestReport{RendererIdentified: true,
		WarmEntry: &mfstall.ClockSample{PositionMS: 120000, AtNS: ms},
		WarmExit:  &mfstall.ClockSample{PositionMS: 720000, AtNS: 600001 * ms}}
	guest.Startup.Stages = map[string]mfstall.Counters{"first-presented": {Calls: 1}}
	guest.Warm.Stages = map[string]mfstall.Counters{"dxgi-present": {SOK: 2, FirstSOKNS: ms, LastSOKNS: 600000 * ms}, "native-view": {Calls: 2, FirstSOKNS: ms, LastSOKNS: 600000 * ms}, "overlay-scene": {Calls: 2, FirstSOKNS: ms, LastSOKNS: 600000 * ms}}
	guest.Warm.WriterAttempts = 3
	guest.Warm.Buffer.ClockViews = 2
	guest.Warm.Writers = []mfstall.WriterEvent{{Paired: true, StartNS: 54 * ms,
		AtNS: [5]int64{55 * ms, 58 * ms, 208 * ms, 209 * ms, 210 * ms}}}
	guest.Warm.Events = []mfstall.Event{
		{Stage: "native-view", PreviousCompletionNS: 52 * ms, EndNS: 213 * ms},
		{Stage: "overlay-scene", PreviousCompletionNS: 53 * ms, EndNS: 214 * ms},
		{Stage: "dxgi-present", PreviousCompletionNS: 50 * ms, EndNS: 217 * ms},
		{Stage: "overlay-scene", PreviousCompletionNS: 300 * ms, EndNS: 415 * ms},
	}
	guest.Warm.ClockIntervals = []mfstall.ClockInterval{{Before: mfstall.ClockSample{AtNS: 51 * ms, PositionMS: 120040},
		After: mfstall.ClockSample{AtNS: 214 * ms, PositionMS: 120203}}}
	build := func() mfGuestReport {
		return buildMFGuestReport(guest, effects, [2]int{640, 480}, "app-position-at-12m", true)
	}
	report := build()
	if !report.Eligible || len(report.Gaps) != 2 || report.Gaps[0].Signature != "mf-transfer-call" ||
		!report.Gaps[0].OverlayGap || report.Gaps[0].AppClock != "advanced" ||
		report.Gaps[1].Signature != "unknown" {
		t.Fatalf("wrong attributed or orphan interval: %+v", report.Gaps)
	}
	serialized, err := json.Marshal(report)
	if err != nil || strings.Contains(string(serialized), "http:") || strings.Contains(string(serialized), "https:") ||
		strings.Contains(string(serialized), "sm22327294") || strings.Contains(string(serialized), "sm22519437") {
		t.Fatal("unexpected identifier or serialization error")
	}
	if r := buildMFGuestReport(guest, effects, [2]int{1280, 720}, "app-position-at-12m", true); r.Eligible || r.Gaps[0].Signature != "unknown" {
		t.Fatal("admitted a run at a different video size")
	}
	guest.Warm.Flight = &mfstall.FlightReport{Omitted: 1}
	if r := build(); !r.Eligible || r.Gaps[0].Signature != "unknown" {
		t.Fatal("missing context fell back to a coarse signature")
	}
	guest.Warm.Flight.Windows = []mfstall.FlightWindow{
		{GapFromNS: 49 * ms, GapToNS: 217 * ms, Complete: true, Signature: "mf-tick"},
		{GapFromNS: 50 * ms, GapToNS: 217 * ms, Complete: true, Signature: "mf-transfer-call"},
	}
	if r := build(); !r.Eligible || r.Gaps[0].Signature != "mf-transfer-call" {
		t.Fatal("signature did not follow the exact recorded window")
	}
	guest.Warm.EventOmitted = 1
	if r := build(); r.Eligible || r.Gaps[0].Signature != "unknown" ||
		r.Measurement.Warm.Flight.Windows[1].Signature != "unknown" {
		t.Fatal("ineligible guest run retained its signature")
	}
	guest.Warm.EventOmitted = 0
	guest.Warm.Flight = nil
	guest.Warm.Buffer.Intervals = []mfstall.BufferInterval{{PossibleFromNS: 55 * ms, FirstSeenNS: 75 * ms, LastSeenNS: 100 * ms, ToNS: 117 * ms}}
	if r := build(); !r.Eligible || r.Gaps[0].Buffer != "observed" || r.Gaps[0].Signature != "unknown" {
		t.Fatal("a buffered interval was attributed to a writer")
	}
	guest.Warm.Buffer.Intervals = nil
	guest.Warm.Events = append(guest.Warm.Events, mfstall.Event{Stage: "dxgi-present", StartNS: 70 * ms, EndNS: 210 * ms})
	if r := build(); r.Gaps[0].Signature != "unknown" {
		t.Fatal("competing slow stages need unknown")
	}
	guest.Warm.EventOmitted = 1
	if r := build(); r.Eligible || r.Gaps[0].Signature != "unknown" {
		t.Fatal("event overflow must withhold classification")
	}
	guest.Warm.EventOmitted = 0
	guest.WarmExit.PositionMS += 251
	if r := build(); r.Eligible {
		t.Fatal("late exit was admitted")
	}
}
