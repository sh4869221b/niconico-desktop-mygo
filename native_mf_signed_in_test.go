//go:build mygo_compare_native_ui && mygo_mf_stall_observer && !mygo_mf_stall_fixture

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/mfstall"
)

func TestNativeSignedInRequiresOptInAndReservesOneLocalFile(t *testing.T) {
	for _, name := range []string{"MYGO_MF_SIGNED_IN_REPORT", "MYGO_NATIVE_BACKEND", "MYGO_GENERATE", "MYGO_COMPARE_NATIVE_GEOMETRY", "MYGO_UNCAPPED"} {
		t.Setenv(name, "")
	}
	roaming, local := os.Getenv("APPDATA"), os.Getenv("LOCALAPPDATA")
	b := &browser{nativeComparisonUI: true, loginState: loginAuthenticated}
	if err := b.configureNativeSignedIn(nil); err != nil || b.nativeSignedIn != nil {
		t.Fatal("ordinary launch started signed-in observation")
	}
	t.Setenv("MYGO_MF_SIGNED_IN_REPORT", "relative.json")
	if err := b.configureNativeSignedIn(nil); err == nil || b.nativeSignedIn != nil {
		t.Fatal("relative report path accepted")
	}
	path := filepath.Join(t.TempDir(), "anonymous.json")
	t.Setenv("MYGO_MF_SIGNED_IN_REPORT", path)
	if err := (&browser{}).configureNativeSignedIn(nil); err == nil {
		t.Fatal("signed-in observation accepted without explicit comparison mode")
	}
	args := []string{"--diagnostic-guest-play", "sm22519437", "--diagnostic-run-dir", filepath.Join(t.TempDir(), "guest")}
	if err := b.configureNativeSignedIn(args); err == nil {
		t.Fatal("signed-in and isolated guest modes were combined")
	}
	t.Setenv("MYGO_UNCAPPED", "1")
	if err := b.configureNativeSignedIn(nil); err == nil {
		t.Fatal("uncapped playback was admitted")
	}
	t.Setenv("MYGO_UNCAPPED", "")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("invalid configuration created a report")
	}
	if err := b.configureNativeSignedIn(nil); err != nil || b.nativeSignedIn == nil || b.nativeGuest != nil {
		t.Fatalf("normal signed-in diagnostic setup failed: %v", err)
	}
	if b.loginState != loginAuthenticated || os.Getenv("APPDATA") != roaming || os.Getenv("LOCALAPPDATA") != local {
		t.Fatal("diagnostic setup changed the normal account or profile")
	}
	if err := (&browser{nativeComparisonUI: true}).configureNativeSignedIn(nil); err == nil {
		t.Fatal("report path was reused")
	}
	if err := b.finishNativeSignedIn(); err != nil {
		t.Fatal(err)
	}
	verifyNativeSignedInReport(t, path, "app-closed-before-limit")
}

func TestNativeSignedInMeasuresOnlyOneOrdinaryHighAttempt(t *testing.T) {
	for _, scenario := range []string{"replacement", "window close", "unconfirmed login", "late selection"} {
		t.Run(scenario, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "anonymous.json")
			f, err := os.Create(path)
			if err != nil {
				t.Fatal(err)
			}
			p := &playerWindow{mode: nativePlayback, target: "https://example.invalid/private-video"}
			g := &nativeSignedInRun{output: f, done: make(chan error, 1)}
			b := &browser{nativeSignedIn: g, player: p, loginState: loginAuthenticated}
			t.Cleanup(func() {
				if b.nativeSignedIn != nil {
					_ = b.finishNativeSignedIn()
				}
			})
			p.native = &nativePlayer{quality: qualityAuto}
			b.startNativeSignedInAttempt(p, p.native)
			if g.probe != nil || g.attempt != nil {
				t.Fatal("auto quality armed observation")
			}
			p.native = &nativePlayer{quality: qualityHigh}
			if scenario == "unconfirmed login" {
				b.loginState = loginGuest
			}
			if scenario == "late selection" {
				p.native.startAt = guestWarmup
			}
			b.startNativeSignedInAttempt(p, p.native)
			var reason string
			switch scenario {
			case "unconfirmed login":
				reason = "login-not-confirmed"
			case "late selection":
				reason = "started-after-lead-in"
			default:
				if g.probe == nil || g.attempt != p.native {
					t.Fatal("ordinary High selection did not arm observation")
				}
				b.closeNativeSignedInPlayer(&playerWindow{})
				if g.reason != "" {
					t.Fatal("an unrelated window closed the trial")
				}
				if scenario == "replacement" {
					p.native = &nativePlayer{quality: qualityHigh}
					b.startNativeSignedInAttempt(p, p.native)
					reason = "player-or-quality-changed"
				} else {
					b.closeNativeSignedInPlayer(p)
					reason = "player-closed"
				}
			}
			if err := b.finishNativeSignedIn(); err != nil {
				t.Fatal(err)
			}
			verifyNativeSignedInReport(t, path, reason)
		})
	}
}

func TestNativeSignedInRequiresMeasured1080pAndStableNoSeekWindow(t *testing.T) {
	hd := [2]int{1920, 1080}
	sd := [2]int{640, 480}
	var g nativeSignedInRun
	if got := g.checkVideo(sd, 15*time.Minute); got != "video-is-not-1080p" || g.size != sd {
		t.Fatal("a High label substituted for actual 1080p")
	}
	g = nativeSignedInRun{}
	if got := g.checkVideo(hd, guestLimit-time.Second); got != "video-shorter-than-12m" {
		t.Fatal("a short video was admitted")
	}
	g = nativeSignedInRun{}
	if g.checkVideo(hd, 15*time.Minute) != "" || g.checkVideo(sd, 15*time.Minute) != "video-size-changed" {
		t.Fatal("the decoded size was not fixed")
	}

	start, end := int64(time.Second), int64(601*time.Second)
	timing := mfstall.Counters{Calls: 60, SOK: 60, FirstSOKNS: start, LastSOKNS: end}
	report := mfstall.GuestReport{RendererIdentified: true,
		WarmEntry: &mfstall.ClockSample{AtNS: start, PositionMS: guestWarmup.Milliseconds()},
		WarmExit:  &mfstall.ClockSample{AtNS: end, PositionMS: guestLimit.Milliseconds()}}
	report.Startup.Stages = map[string]mfstall.Counters{"first-presented": {Calls: 1}}
	report.Warm.Stages = map[string]mfstall.Counters{"dxgi-present": timing, "native-view": timing, "overlay-scene": timing}
	report.Warm.WriterAttempts = 60
	effects := guestEffects{Samples: 60}
	build := func() mfGuestReport {
		return buildMFPlaybackReport(report, effects, hd, hd, "app-position-at-12m", true)
	}
	if r := build(); !r.Eligible {
		t.Fatalf("a complete synthetic 1080p window was rejected: %v", r.Reasons)
	}
	report.LeadIn.Stages = map[string]mfstall.Counters{"seek": {Calls: 1}}
	if r := build(); r.Eligible {
		t.Fatal("admitted a seek before the warm window")
	}
	report.LeadIn.Stages = nil
	report.Warm.Stages["seek"] = mfstall.Counters{Calls: 1}
	if r := build(); r.Eligible {
		t.Fatal("admitted a seek in the warm window")
	}
	delete(report.Warm.Stages, "seek")
	report.ScopeIncomplete = true
	if r := build(); r.Eligible {
		t.Fatal("admitted incomplete engine or renderer ownership")
	}
}

func verifyNativeSignedInReport(t *testing.T, path, reason string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if text := string(data); strings.Contains(text, "example.invalid") || strings.Contains(text, "private-video") {
		t.Fatal("playback target leaked into the report")
	}
	var report nativeSignedInReport
	if err := json.Unmarshal(data, &report); err != nil ||
		report.Schema != "mygo-mf-signed-in-1080p-v1" || report.Termination != reason || report.Eligible {
		t.Fatalf("unexpected signed-in receipt: %v, %q", err, report.Termination)
	}
}
