//go:build mygo_mf_threadtime

package main

import (
	"testing"
	"time"
)

func TestLoginTimingPhaseAndCapacity(t *testing.T) {
	for raw, want := range map[string]time.Duration{"": 0, "0": 0, "25": 25 * time.Second} {
		if got, err := loginPhase(raw); got != want || err != nil {
			t.Fatalf("phase %q: %v %v", raw, got, err)
		}
	}
	for _, raw := range []string{"-25", "1", "60", "25s"} {
		if _, err := loginPhase(raw); err == nil {
			t.Fatalf("accepted %q", raw)
		}
	}
	var m loginMarkers
	first := m.add(0, loginTick, 1)
	if got := m.add(first, loginDispatch, 2); got != first {
		t.Fatal("lost correlation ID")
	}
	if second := m.add(0, loginTick, 3); second == first {
		t.Fatal("reused ID")
	}
	m.add(first, loginCookieEnd, 0)
	for range 256 {
		m.add(first, loginApplyEnd, 4)
	}
	if m.used != 256 || m.dropped != 4 || m.rows[1].ID != first {
		t.Fatalf("wrong bounded receipt: %d %d", m.used, m.dropped)
	}
}
