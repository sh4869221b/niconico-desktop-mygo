//go:build mygo_mf_stage_diag && mygo_mf_stage_recheck

package main

import (
	"net/http"
	"testing"
	"time"
)

func TestMFRecheckOptInIsFixedAndDefaultOff(t *testing.T) {
	for _, tc := range []struct {
		value          string
		args           []string
		override       string
		enabled, valid bool
	}{
		{"", []string{home}, "legacy.json", false, true},
		{"1", nil, "", true, true},
		{"yes", nil, "", false, false},
		{"1", []string{recheckTarget}, "", false, false},
		{"1", nil, "other.json", false, false},
	} {
		on, ok := recheckOptIn(tc.value, tc.args, tc.override)
		if on != tc.enabled || ok != tc.valid {
			t.Fatalf("unexpected opt-in: %+v", tc)
		}
	}
}

func TestMFRecheckSequencesProductionAccountResponses(t *testing.T) {
	c := newCatalog(func(string) (*http.Cookie, error) {
		return &http.Cookie{Name: "user_session", Value: "synthetic", Secure: true}, nil
	})
	c.http.Transport = requestFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodGet || r.URL.Path != accountStatusPath {
			t.Fatal("unexpected account request")
		}
		return collectionResponse(map[string]any{"id": 1}), nil
	})
	state, access := recheckLoginState(t.Context(), c)
	if state != loginAuthenticated || access != "" {
		t.Fatal("fixture rejected")
	}
	phase, why := recheckTransition(recheckInitial, 10, 9, state, true, false)
	if phase != recheckInitial || why != "" {
		t.Fatal("stale ticket advanced phase")
	}
	phase, why = recheckTransition(phase, 10, 10, state, true, false)
	if phase != recheckManual || why != "" {
		t.Fatal("startup did not request recheck")
	}
	phase, why = recheckTransition(phase, 11, 10, state, true, false)
	if phase != recheckManual || why != "" {
		t.Fatal("late startup completion started playback")
	}
	phase, why = recheckTransition(phase, 11, 11, state, true, false)
	if phase != recheckStarting || why != "" {
		t.Fatal("manual recheck did not authorize the playback test")
	}
	if got := routeFor(recheckTarget); got.kind != screenVideo || got.key != "so41178183" || got.startTime() != 0 {
		t.Fatal("fixed target does not enter the regular video route at zero")
	}

	c.http.Transport = requestFunc(func(*http.Request) (*http.Response, error) {
		return testResponse(http.StatusForbidden, ""), nil
	})
	state, access = recheckLoginState(t.Context(), c)
	if state != loginUnknown || access != "login-access-denied" {
		t.Fatal("403 was mistaken for login expiry")
	}
	if _, why := recheckTransition(recheckManual, 11, 11, loginGuest, true, false); why != "login-required" {
		t.Fatal("guest was allowed to start")
	}
	if _, why := recheckTransition(recheckManual, 11, 11, loginUnknown, false, true); why != "login-timeout" {
		t.Fatal("deadline not distinguished")
	}
}

func TestMFRecheckPlaybackReceipts(t *testing.T) {
	size := [2]int{1920, 1080}
	for _, tc := range []struct {
		size                    [2]int
		ready, confirmed, ended bool
		pos                     time.Duration
		playing, done           bool
		reason                  string
	}{
		{size, false, true, false, 0, false, false, ""},
		{size, true, false, false, 210 * time.Second, false, false, ""},
		{size, true, true, false, 10 * time.Second, true, false, ""},
		{size, true, true, false, 210 * time.Second, true, true, ""},
		{size, true, true, true, 200 * time.Second, false, false, "ended-before-limit"},
		{[2]int{640, 480}, true, true, false, 10 * time.Second, false, false, "decoded-size-not-1080p"},
	} {
		p, d, r := recheckPicture(tc.size, tc.ready, tc.confirmed, tc.ended, tc.pos)
		if p != tc.playing || d != tc.done || r != tc.reason {
			t.Fatalf("unexpected playback decision: %+v", tc)
		}
	}
}
