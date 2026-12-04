//go:build windows && mygo_mf_stage_diag && mygo_mf_stage_recheck

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/mfstage"
)

const mfRecheckBuild = true

type mfRecheckScenario struct {
	run *mfRecheckRun
}

type mfRecheckRun struct {
	// The watchdog reads only the atomic phase and writes its own receipt.
	phase          atomic.Uint32
	lastPositionMS atomic.Int64
	finalizing     atomic.Bool
	once           sync.Once
	output         *os.File
	dir            string
	timer          *time.Timer
	origin         time.Time
	code           int // published by once
	expected       uint64
	player         *playerWindow
	attempt        *nativePlayer
}

type mfRecheckReceipt struct {
	Prewarm          bool            `json:"prewarm"`
	Schema           int             `json:"schema"`
	Outcome          string          `json:"outcome"`
	Phase            string          `json:"phase"`
	ElapsedMS        int64           `json:"elapsed_ms"`
	PositionMS       int64           `json:"last_confirmed_position_ms"`
	StageMeasurement *mfstage.Report `json:"stage_measurement,omitempty"`
}

func (s *mfRecheckScenario) configure(args []string) int {
	enabled, valid := recheckOptIn(os.Getenv("MYGO_MF_RECHECK_SCENARIO"), args, os.Getenv("MYGO_MF_STAGE_REPORT"))
	if !valid {
		fmt.Fprintln(os.Stderr, "Invalid MF recheck scenario opt-in or conflicting arguments")
		return 2
	}
	if !enabled {
		return 0
	}
	wd, err := os.Getwd()
	volume := filepath.VolumeName(wd)
	if err != nil || len(volume) != 2 || volume[1] != ':' {
		fmt.Fprintln(os.Stderr, "MF recheck requires a local working directory")
		return 3
	}
	out, err := os.OpenFile("mygo-mf-recheck-scenario.json", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		fmt.Fprintln(os.Stderr, "MF recheck report unavailable; check directory permission and use a fresh directory")
		return 3
	}
	r := &mfRecheckRun{output: out, origin: time.Now()}
	dir, err := os.MkdirTemp("", "mygo-mf-recheck-")
	if err != nil {
		r.finish("isolated-settings-unavailable", 0, nil)
		return r.code
	}
	r.dir = dir
	s.run = r
	r.timer = time.AfterFunc(time.Until(r.origin.Add(recheckLimit)), func() {
		// The main thread may be blocked in a platform call. Do not wait for
		// it or try to snapshot its renderer from the watchdog.
		r.finish("timeout", time.Duration(r.lastPositionMS.Load())*time.Millisecond, nil)
		os.Exit(124)
	})
	return 0
}

func (s *mfRecheckScenario) active() bool        { return s.run != nil }
func (s *mfRecheckScenario) settingsDir() string { return s.run.dir }
func (s *mfRecheckScenario) stateKey(key string) string {
	if s.active() {
		return ""
	}
	return key
}

func (s *mfRecheckScenario) applySettings(b *browser) {
	if s.active() {
		b.playMode, b.nativeQuality = nativePlayback, qualityHigh
		b.nativeDisplay = nativeDisplayPreferences{Danmaku: "show"}
		b.historySettingsPath, b.historyDisabled = "", true
		b.closeHelpAcknowledged = true
	}
}

func (s *mfRecheckScenario) beforeStartupLogin(ticket uint64) {
	if s.active() {
		s.run.expected = ticket
	}
}

func (s *mfRecheckScenario) loginResult(b *browser, ticket uint64, state loginState, applied, expired bool, accessIssue string) {
	r := s.run
	if r == nil || r.finalizing.Load() {
		return
	}
	phase := recheckPhase(r.phase.Load())
	next, failure := recheckTransition(phase, r.expected, ticket, state, applied, expired)
	if failure != "" {
		if failure == "login-unavailable" && accessIssue != "" {
			failure = accessIssue
		}
		s.fail(failure)
		return
	}
	if next == phase {
		return
	}
	r.phase.Store(uint32(next))
	if next == recheckManual {
		r.expected = b.loginEvidence.next + 1
		// Same handler as the toolbar's manual confirmation. Dispatch the
		// next check after the startup completion has left the UI queue.
		expected := r.expected
		go mygo.RunOnMain(func() {
			if !b.closed && !r.finalizing.Load() {
				if b.loginEvidence.next+1 != expected {
					s.fail("login-request-changed")
					return
				}
				b.checkLogin()
			}
		})
		return
	}
	b.openPlayerMode(recheckTarget, nativePlayback)
}

func (s *mfRecheckScenario) startVideo(b *browser, p *playerWindow, n *nativePlayer) bool {
	r := s.run
	if r.finalizing.Load() {
		return false
	}
	if r.player != nil || recheckPhase(r.phase.Load()) != recheckStarting ||
		p != b.player || p.target != recheckTarget || p.mode != nativePlayback ||
		n.quality != qualityHigh || n.startAt != 0 || b.loginState != loginAuthenticated {
		s.fail("unexpected-player-start")
		return false
	}
	n.stage.rec = mfstage.StartCommentComparison(p.win.NativeHandle())
	if n.stage.rec == nil {
		s.fail("stage-recorder-unavailable")
		return false
	}
	r.player, r.attempt = p, n
	return true
}

func (s *mfRecheckScenario) streamFailed(p *playerWindow, n *nativePlayer, err error) {
	if r := s.run; r != nil && p == r.player && n == r.attempt {
		if errors.Is(err, errSignIn) {
			s.fail("playback-login-required")
		} else {
			s.fail("playback-request-failed")
		}
	}
}

func (s *mfRecheckScenario) noStream(p *playerWindow, n *nativePlayer) {
	if r := s.run; r != nil && p == r.player && n == r.attempt && !n.loadingStream {
		s.fail("mf-start-or-playback-failed")
	}
}

func (s *mfRecheckScenario) observeVideo(p *playerWindow, n *nativePlayer, position time.Duration, confirmed bool) {
	r := s.run
	if r == nil || p != r.player || n != r.attempt || r.finalizing.Load() {
		return
	}
	w, h := n.stream.Size()
	playing, done, failure := recheckPicture([2]int{w, h}, n.stream.Ready() && !n.stream.Preparing(),
		confirmed, n.stream.Ended(), position)
	if failure != "" {
		s.fail(failure)
		return
	}
	if playing {
		r.lastPositionMS.Store(position.Milliseconds())
		r.phase.Store(uint32(recheckPlaying))
	}
	if done && r.finalizing.CompareAndSwap(false, true) {
		go mygo.RunOnMain(func() {
			if p.native != n || n.stage.rec == nil {
				r.finish("player-closed", position, nil)
			} else {
				report := n.stage.rec.Stop()
				n.stage.rec = nil
				outcome := "completed"
				if !report.Complete || report.DecodedWH != [2]uint32{1920, 1080} ||
					!report.Geometry.Danmaku || !report.Geometry.List || !report.Geometry.Follow {
					outcome = "measurement-ineligible"
				}
				r.finish(outcome, position, &report)
			}
			mygo.App.Quit()
		})
	}
}

func (s *mfRecheckScenario) fail(reason string) {
	if r := s.run; r != nil && r.finalizing.CompareAndSwap(false, true) {
		go func() {
			r.finish(reason, time.Duration(r.lastPositionMS.Load())*time.Millisecond, nil)
			mygo.App.Quit()
		}()
	}
}

func (r *mfRecheckRun) finish(reason string, pos time.Duration, report *mfstage.Report) {
	r.once.Do(func() {
		r.finalizing.Store(true)
		if reason != "completed" {
			r.code = 1
		}
		err := json.NewEncoder(r.output).Encode(mfRecheckReceipt{
			Schema: 2, Prewarm: danmakuPrewarmEnabled, Outcome: reason, Phase: recheckPhase(r.phase.Load()).name(),
			ElapsedMS: time.Since(r.origin).Milliseconds(), PositionMS: pos.Milliseconds(),
			StageMeasurement: report,
		})
		closeErr := r.output.Close()
		if err != nil || closeErr != nil {
			fmt.Fprintln(os.Stderr, "Could not close the MF recheck receipt successfully")
			r.code = 3
		}
	})
}

func (s *mfRecheckScenario) appReturned(appError bool) int {
	if r := s.run; r != nil {
		reason := "app-closed-before-limit"
		if appError {
			reason = "app-start-or-loop-failed"
		}
		r.finish(reason, 0, nil)
		r.timer.Stop()
		if os.RemoveAll(r.dir) != nil {
			fmt.Fprintln(os.Stderr, "Could not remove the isolated MF recheck settings directory")
			return 3
		}
		if appError && r.code == 0 {
			return 1
		}
		return r.code
	}
	return 0
}

func (s *mfRecheckScenario) playerClosed(p *playerWindow) {
	if s.run != nil && s.run.player == p {
		s.fail("player-closed")
	}
}
