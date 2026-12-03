//go:build mygo_mf_stall_observer

package mfstall

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRendererKeyEvidenceFollowsOneTextureThroughRelease(t *testing.T) {
	r := StartGuestFlight()
	if r == nil {
		t.Fatal("observer already active")
	}
	t.Cleanup(func() { r.FinishGuest() })
	const engine, renderer, texture, other = 1, 2, 3, 4
	NewVideoSurface(engine, texture)
	NewVideoSurface(engine, other)
	observeWriter := func(resource uint64) (ReaderKeyObservation, int64) {
		w := BeginWriter(engine, resource, 0)
		if w.r == nil {
			t.Fatal("selected writer was ignored")
		}
		w.End()
		return w.event.RendererAtAcquire, w.event.StartNS
	}

	if evidence, _ := observeWriter(texture); evidence.State != "unobserved" {
		t.Fatal("invented a renderer owner before any read")
	}
	acquire := BeginReader(renderer, texture)
	if evidence, _ := observeWriter(texture); evidence.State != "acquire-in-flight" {
		t.Fatalf("wrong pending acquisition: %+v", evidence)
	}
	acquire.End(0)
	if evidence, _ := observeWriter(texture); evidence.State != "acquired" || evidence.AcquireToNS == 0 {
		t.Fatalf("missing observed reader hold: %+v", evidence)
	}
	if evidence, _ := observeWriter(other); evidence.State != "unobserved" {
		t.Fatal("another texture inherited the reader's state")
	}
	FirstPicture(engine)
	release := BeginReaderRelease(renderer, TrackRendererKey(7, texture))
	if evidence, _ := observeWriter(texture); evidence.State != "release-in-flight" || evidence.ReleaseFromNS < evidence.AcquireToNS {
		t.Fatalf("wrong pending release: %+v", evidence)
	}
	// The report phase can change while a call is in progress. The
	// lifetime ledger must still record its return.
	r.ObservePlayback(WarmStart, true, false)
	release.End(0)
	released, writerAt := observeWriter(texture)
	if released.State != "released" || released.ReleaseHR != 0 || released.ReleaseToNS < released.ReleaseFromNS ||
		released.ReleaseToNS > writerAt {
		t.Fatalf("missing successful release before writer: %+v", released)
	}
	BeginReader(renderer, texture).End(0x102)
	failed, _ := observeWriter(texture)
	if failed.State != "acquire-failed" || failed.AcquireHR != 0x102 || failed.ReleaseToNS != 0 {
		t.Fatalf("timeout was reported as a release or hold: %+v", failed)
	}
	BeginReader(renderer, texture).End(0)
	BeginReaderRelease(renderer, TrackRendererKey(7, texture)).End(0x80004005)
	failed, _ = observeWriter(texture)
	if failed.State != "release-failed" || failed.ReleaseHR != 0x80004005 || failed.ReleaseToNS == 0 {
		t.Fatalf("failed release was treated as success: %+v", failed)
	}
	if released.State != "released" {
		t.Fatal("later calls rewrote an earlier writer snapshot")
	}
	if s := BeginReaderRelease(99, TrackRendererKey(7, texture)); s.r != nil {
		t.Fatal("another renderer entered the selected texture's ledger")
	}
	if report := r.FinishGuest(); !report.ScopeIncomplete || report.Warm.Stages["renderer-release-key"].Calls != 1 {
		t.Fatal("release result or renderer exclusion was not reported")
	}
}

func TestRendererLedgerOffWithoutFlightAndUnknownOnMismatchedPair(t *testing.T) {
	r := StartGuest()
	if r == nil {
		t.Fatal("observer already active")
	}
	t.Cleanup(func() { r.FinishGuest() })
	NewVideoSurface(1, 2)
	BeginReader(3, 2).End(0)
	if s := BeginReaderRelease(3, TrackRendererKey(7, 2)); s.r != nil {
		t.Fatal("optional release recording was enabled without the flight recorder")
	}
	w := BeginWriter(1, 2, 0)
	w.End()
	data, err := json.Marshal(w.event)
	if err != nil || strings.Contains(string(data), "renderer_at_acquire") {
		t.Fatal("optional evidence leaked into the regular observer report")
	}
	r.FinishGuest()

	r = StartGuestFlight()
	if r == nil {
		t.Fatal("observer already active")
	}
	NewVideoSurface(1, 2)
	BeginReader(3, 2).End(0x80)
	w = BeginWriter(1, 2, 0)
	w.End()
	if w.event.RendererAtAcquire.State != "acquire-failed" || w.event.RendererAtAcquire.AcquireHR != 0x80 {
		t.Fatal("abandonment was recorded as exclusive ownership")
	}
	// A release after a failed acquire can never establish that a valid
	// ownership handoff occurred.
	BeginReaderRelease(3, TrackRendererKey(7, 2)).End(0)
	w = BeginWriter(1, 2, 0)
	w.End()
	if w.event.RendererAtAcquire.State != "ambiguous" {
		t.Fatal("unmatched release became ownership evidence")
	}
}

func TestRendererReleaseAndExistingReadbackCanWithholdSoleStageSignature(t *testing.T) {
	for _, scenario := range []struct {
		name  string
		extra []flightRow
		want  string
	}{
		{"writer only", nil, "writer-post-transfer"},
		{"competing release", []flightRow{{stage: ReadRelease, start: 1020 * flightMS, end: 1200 * flightMS}}, "unknown"},
		{"software readback", []flightRow{{stage: Readback, start: 1185 * flightMS, end: 1215 * flightMS}}, "unknown"},
	} {
		f := injectedFlight()
		for i := range f.recent[:f.count] {
			f.recent[i].writer.Injected = false
		}
		for _, row := range scenario.extra {
			f.add(1222*flightMS, row, 0)
		}
		for at := int64(1224); at <= 1500; at += 16 {
			flightFrame(f, at)
		}
		if window := f.report(false).Windows[0]; !window.Complete || window.Signature != scenario.want {
			t.Fatalf("%s has complete=%t and signature %s", scenario.name, window.Complete, window.Signature)
		}
	}
}
