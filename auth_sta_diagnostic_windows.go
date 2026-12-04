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
	if os.Getenv("MYGO_AUTH_STA") != "1" || b.loginSTAUnavailable {
		return false
	}
	if b.loginClosing() || b.loginBusy || b.session == nil || b.official || b.openingOfficial {
		return true
	}
	if !authDiagnosticInFlight.CompareAndSwap(false, true) {
		return true
	}
	session := b.session
	start := authQPC()
	b.checkLoginWith(func(ctx context.Context, normal catalog) (loginState, bool) {
		defer authDiagnosticInFlight.Store(false)
		read, err := session.Cookies.DiagnosticAuthCookieReader()
		if err != nil {
			log.Printf("auth_sta %d %d %d", start, authQPC(), 0)
			return loginUnknown, false
		}
		probe := normal
		available := true
		probe.session = func(target string) (*http.Cookie, error) {
			return readSessionCookie(func(f mygo.CookieFilter) ([]mygo.Cookie, error) {
				cookies, err := read(ctx, f)
				available = err == nil
				return cookies, err
			}, target, time.Now())
		}
		state := probe.checkLogin(ctx)
		outcome := 1
		if !available {
			outcome = 0
		}
		log.Printf("auth_sta %d %d %d", start, authQPC(), outcome)
		return state, available
	}, 2)
	return true
}

func authCheckTiming(source int) func() {
	mode := os.Getenv("MYGO_AUTH_STA")
	if mode != "0" && mode != "1" {
		return func() {}
	}
	start := authQPC()
	return func() { log.Printf("auth_check %d %d %d", source, start, authQPC()) }
}
