//go:build mygo_compare_native_ui

package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui/video"
)

func TestGuestEarlyEndKeepsCurrentConfirmedPositionAndSeparateEvidence(t *testing.T) {
	for _, capture := range []bool{false, true} {
		g := &nativeGuestRun{positionObserved: true, lastPositionMS: 500, captureTerminal: capture}
		quits := 0
		g.quit = func() { quits++ }
		n := &nativePlayer{terminalSnapshot: func() video.MPVTerminal {
			if quits != 0 {
				t.Fatal("snapshot taken after quit")
			}
			return video.MPVTerminal{EOFKnown: true, Closed: true, PositionMS: 1100}
		}}
		g.endBeforeLimit(n, time.Second, 3*time.Minute, true)
		if g.lastPositionMS != 1000 || g.reason != "ended-before-limit" || quits != 1 {
			t.Fatalf("stale or wrong outcome: %+v", g)
		}
		if capture && (!g.terminal.MPV.Closed || g.terminal.MPV.EOF || g.terminal.MPV.EndFileEvents != 0 ||
			*g.terminal.PositionMS != 1000 || *g.terminal.DurationMS != 180000) {
			t.Fatalf("lost distinct app and backend observations: %+v", g.terminal)
		}
		if !capture && g.terminal != nil {
			t.Fatal("default collected terminal diagnostics")
		}
	}
}

func TestGuestUnconfirmedEndDoesNotReplaceLastConfirmedPosition(t *testing.T) {
	g := &nativeGuestRun{positionObserved: true, lastPositionMS: 500, captureTerminal: true, quit: func() {}}
	g.endBeforeLimit(&nativePlayer{}, time.Second, 0, false)
	if g.lastPositionMS != 500 || g.terminal.PositionTrusted || *g.terminal.PositionMS != 1000 {
		t.Fatalf("unconfirmed position replaced confirmed evidence: %+v", g.terminal)
	}
}

func TestGuestFailureCapturesBeforeRelayIsCleared(t *testing.T) {
	g := &nativeGuestRun{captureTerminal: true}
	b := &browser{nativeGuest: g}
	hls := &hlsTerminalEvidence{}
	hls.update(func(s *hlsTerminalSnapshot) { s.RejectedResponses = 1 })
	n := &nativePlayer{cancel: func() {}, relay: &hlsRelay{terminal: hls}, terminalSnapshot: func() video.MPVTerminal {
		return video.MPVTerminal{EndFileEvents: 1, EndFileData: true, EndFileReason: 4, EndFileError: -13, EngineError: true}
	}}
	b.enableNativeGuestTerminal(n)
	n.failStream("synthetic failure")
	if n.relay != nil || g.terminal.Observation != "fail-stream" || !g.terminal.MPV.EngineError ||
		g.terminal.HLS.RejectedResponses != 1 || g.terminal.PositionMS != nil {
		t.Fatalf("failure evidence was lost or interpreted as EOF: %+v", g.terminal)
	}
}
