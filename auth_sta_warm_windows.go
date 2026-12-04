//go:build windows && amd64 && !mygo_nowebview && mygo_auth_sta_diagnostic

package main

import (
	"log"
	"os"
	"time"

	"github.com/egoist/mygo"
)

// All fields are owned by the application thread. Only the owner handle
// crosses to the periodic check worker.
type diagnosticAuthWarm struct {
	owner   *mygo.DiagnosticRetainedAuthSTA
	session *mygo.Session
	check   uint64

	attempted, ready, retired bool
}

func (w *diagnosticAuthWarm) available() bool {
	if !w.ready || w.owner == nil {
		return false
	}
	select {
	case <-w.owner.Done():
		return false
	default:
		return true
	}
}

func (b *browser) canPrewarmDiagnosticAuthSTA() bool {
	return !b.loginClosing() && !b.official && !b.openingOfficial &&
		b.session != nil && b.player == nil && b.playbackRequest == 0
}

func (b *browser) prewarmDiagnosticAuthSTA() {
	warm := &b.authWarm
	if os.Getenv("MYGO_AUTH_STA") != "2" || warm.attempted || warm.retired {
		return
	}
	warm.attempted = true
	if !b.canPrewarmDiagnosticAuthSTA() {
		return
	}
	start := authQPC()
	owner, err := b.session.Cookies.StartDiagnosticRetainedAuthSTA()
	if err != nil {
		warm.retired = true
		end := authQPC()
		go authSTAWarmReady(start, end, 0, err)
		return
	}
	warm.owner, warm.session = owner, b.session
	// The application loop has stopped before OnQuit. The owner needs only
	// its own STA to drain. Limit the join even if native COM stops responding.
	mygo.App.OnQuit(func() {
		owner.Stop()
		begin := authQPC()
		joined := 0
		timer := time.NewTimer(10 * time.Second)
		defer timer.Stop()
		select {
		case <-owner.Done():
			joined = 1
		case <-timer.C:
		}
		log.Printf("auth_sta_warm_close %d %d %d", begin, authQPC(), joined)
	})
	go func() {
		err := owner.WaitReady()
		accepted := 0
		end := authQPC()
		mygo.RunOnMain(func() {
			if err != nil || warm.retired || !b.canPrewarmDiagnosticAuthSTA() || b.session != warm.session {
				b.retireDiagnosticAuthSTA()
				return
			}
			warm.ready = true
			end = authQPC()
			accepted = 1
		})
		if accepted == 0 {
			owner.Stop()
		}
		authSTAWarmReady(start, end, accepted, err)
	}()
}

func authSTAWarmReady(start, end int64, accepted int, err error) {
	stage, reason, hasHRESULT, hresult := mygo.DiagnosticAuthSTAStatus(err, false)
	if err == nil {
		stage = 0
	}
	nativeCode := 0
	if hasHRESULT {
		nativeCode = 1
	}
	log.Printf("auth_sta_warm_ready %d %d %d %d %d %d %d", start, end, accepted, stage, reason, nativeCode, hresult)
}

func (b *browser) diagnosticAuthPlaybackStarting() {
	if os.Getenv("MYGO_AUTH_STA") != "2" || b.playbackRequest != 0 {
		return
	}
	stamp := authQPC()
	ready := 0
	if b.authWarm.available() {
		ready = 1
	} else {
		// A late readiness callback must never enable the retained route.
		b.retireDiagnosticAuthSTA()
	}
	go log.Printf("auth_sta_warm_play %d %d", stamp, ready)
}

func (b *browser) retireDiagnosticAuthSTA() {
	warm := &b.authWarm
	if warm.retired {
		return
	}
	warm.retired, warm.ready = true, false
	if warm.owner != nil {
		warm.owner.Stop()
	}
	if b.loginBusy && warm.check != 0 && b.loginCheck == warm.check {
		b.loginCheck++
		if b.loginCancel != nil {
			b.loginCancel()
			b.loginCancel = nil
		}
		b.loginBusy = false
	}
}
