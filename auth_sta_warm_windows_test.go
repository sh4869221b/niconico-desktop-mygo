//go:build windows && amd64 && !mygo_nowebview && mygo_auth_sta_diagnostic

package main

import (
	"context"
	"testing"

	"github.com/egoist/mygo"
)

func TestRetainedDiagnosticFallsBackWhenPlaybackStartedBeforeWarm(t *testing.T) {
	t.Setenv("MYGO_AUTH_STA", "2")
	b := &browser{session: &mygo.Session{}}
	if !b.canPrewarmDiagnosticAuthSTA() {
		t.Fatal("idle application was not eligible")
	}
	b.playbackRequest++
	if b.canPrewarmDiagnosticAuthSTA() {
		t.Fatal("playback request was not treated as active")
	}
	b.prewarmDiagnosticAuthSTA()
	if b.authWarm.owner != nil || b.authWarm.ready || b.tryDiagnosticAuthTick() {
		t.Fatal("retained mode tried to open an owner during playback")
	}
}

func TestRetainedDiagnosticRetirementInvalidatesOnlyItsOwnCheck(t *testing.T) {
	for _, check := range []uint64{10, 11} {
		ctx, cancel := context.WithCancel(t.Context())
		b := &browser{loginCheck: 10, loginBusy: true, loginCancel: cancel}
		b.authWarm.check, b.authWarm.ready = check, true
		b.retireDiagnosticAuthSTA()
		b.retireDiagnosticAuthSTA()
		if !b.authWarm.retired || b.authWarm.ready {
			t.Error("retired owner remained eligible")
		}
		if check == 10 {
			if ctx.Err() == nil || b.loginCheck != 11 || b.loginBusy {
				t.Error("retirement did not discard the current retained result")
			}
		} else if ctx.Err() != nil || b.loginCheck != 10 || !b.loginBusy {
			t.Error("retirement canceled a different login check")
		}
		cancel()
	}
}
