//go:build windows && amd64 && !mygo_nowebview && mygo_auth_sta_diagnostic

package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/egoist/mygo"
)

var authDiagnosticInFlight atomic.Bool

var authDiagnosticQPC = syscall.NewLazyDLL("kernel32.dll").NewProc("QueryPerformanceCounter")

func authQPC() int64 {
	var qpc int64
	authDiagnosticQPC.Call(uintptr(unsafe.Pointer(&qpc)))
	return qpc
}

func (b *browser) tryDiagnosticAuthTick() bool {
	mode := os.Getenv("MYGO_AUTH_STA")
	if (mode != "1" && mode != "2") || b.loginSTAUnavailable {
		return false
	}
	var warm *mygo.DiagnosticRetainedAuthSTA
	if mode == "2" {
		if b.authWarm.session != b.session && b.authWarm.owner != nil {
			b.retireDiagnosticAuthSTA()
		}
		if !b.authWarm.available() {
			return false
		}
		warm = b.authWarm.owner
	}
	if b.loginClosing() || b.loginBusy || b.session == nil || b.official || b.openingOfficial {
		return true
	}
	if !authDiagnosticInFlight.CompareAndSwap(false, true) {
		return true
	}
	session := b.session
	start := authQPC()
	b.checkLoginWith(func(ctx context.Context, normal catalog, check uint64, timing *mygo.DiagnosticAuthSTATiming) (loginState, bool) {
		defer authDiagnosticInFlight.Store(false)
		finishSnapshot := timing.Begin(mygo.DiagnosticAuthSnapshot)
		var read func(context.Context, mygo.CookieFilter) ([]mygo.Cookie, error)
		var err error
		if warm != nil {
			read = func(ctx context.Context, filter mygo.CookieFilter) ([]mygo.Cookie, error) {
				return warm.Read(ctx, filter, timing)
			}
		} else {
			read, err = session.Cookies.DiagnosticAuthCookieReader(timing)
		}
		finishSnapshot()
		if err != nil {
			authSTAResult(check, start, false, err, false)
			return loginUnknown, false
		}
		probe := normal
		probe.beginHTTP = func() func() { return timing.Begin(mygo.DiagnosticAuthHTTP) }
		var cookieErr error
		cookieRead := false
		probe.session = func(target string) (*http.Cookie, error) {
			return readSessionCookie(func(f mygo.CookieFilter) ([]mygo.Cookie, error) {
				cookieRead = true
				cookies, err := read(ctx, f)
				cookieErr = err
				return cookies, err
			}, target, time.Now())
		}
		state := probe.checkLogin(ctx)
		available := cookieErr == nil
		detail := cookieErr
		if detail == nil && state == loginUnknown {
			detail = ctx.Err()
		}
		authSTAResult(check, start, cookieRead && available, detail, state == loginUnknown)
		if warm != nil && cookieRead {
			reused := 0
			if available {
				reused = 1
			}
			log.Printf("auth_sta_reuse %d %d %d", check, start, reused)
		}
		return state, available
	}, 2)
	if warm != nil {
		b.authWarm.check = b.loginCheck
	}
	return true
}

func authCheckTiming(source int) func() {
	mode := os.Getenv("MYGO_AUTH_STA")
	if mode != "0" && mode != "1" && mode != "2" {
		return func() {}
	}
	start := authQPC()
	return func() { log.Printf("auth_check %d %d %d", source, start, authQPC()) }
}

func authSTAResult(check uint64, start int64, available bool, err error, accountUnavailable bool) {
	end := authQPC()
	success := 0
	if available {
		success = 1
	}
	stage, reason, hasHRESULT, hresult := mygo.DiagnosticAuthSTAStatus(err, accountUnavailable)
	nativeCode := 0
	if hasHRESULT {
		nativeCode = 1
	}
	log.Printf("auth_sta %d %d %d", start, end, success)
	log.Printf("auth_sta_detail %d %d %d %d %d %d %d", check, start, end, stage, reason, nativeCode, hresult)
}

func newAuthSTATiming() *mygo.DiagnosticAuthSTATiming {
	return mygo.NewDiagnosticAuthSTATiming(authQPC)
}

func authSTADisposition(check uint64, disposition int, timing *mygo.DiagnosticAuthSTATiming) {
	log.Printf("auth_sta_apply %d %d %d", check, authQPC(), disposition)
	timing.Intervals(func(phase int, start, end int64) {
		log.Printf("auth_sta_span %d %d %d %d", check, phase, start, end)
	})
}
