//go:build windows && amd64 && !mygo_nowebview && mygo_auth_sta_diagnostic

package d3d11

import (
	"log"
	"os"
	"sync/atomic"
	"syscall"
	"unsafe"
)

type authPresentTiming struct {
	previous int64
	frames   uint64
}

type authPresentEvent struct {
	window            uintptr
	frame             uint64
	previous, current int64
}

var (
	authPresentEvents    chan authPresentEvent
	authPresentFrequency int64
	authPresentBudget    atomic.Int64
)

func init() {
	mode := os.Getenv("MYGO_AUTH_STA")
	if mode != "0" && mode != "1" && mode != "2" {
		return
	}
	ok, _, _ := kernelProc("QueryPerformanceFrequency").Call(uintptr(unsafe.Pointer(&authPresentFrequency)))
	if ok == 0 || authPresentFrequency <= 0 {
		return
	}
	authPresentBudget.Store(2048)
	authPresentEvents = make(chan authPresentEvent, 256)
	go func() {
		log.Printf("auth_qpc_frequency %d", authPresentFrequency)
		for e := range authPresentEvents {
			log.Printf("auth_present %d %d %d %d", e.window, e.frame, e.previous, e.current)
		}
	}()
}

func kernelProc(name string) *syscall.LazyProc {
	return syscall.NewLazyDLL("kernel32.dll").NewProc(name)
}

var authPresentCounter = kernelProc("QueryPerformanceCounter")

// Only report first successful Present, long gaps, and a sparse denominator.
// Logging runs outside the draw thread.
func (p *authPresentTiming) record(window uintptr) {
	if authPresentEvents == nil || authPresentBudget.Load() <= 0 {
		return
	}
	var now int64
	ok, _, _ := authPresentCounter.Call(uintptr(unsafe.Pointer(&now)))
	if ok == 0 {
		return
	}
	previous := p.previous
	p.previous = now
	p.frames++
	if p.frames != 1 && p.frames%120 != 0 && now-previous < authPresentFrequency/10 {
		return
	}
	if authPresentBudget.Add(-1) < 0 {
		return
	}
	select {
	case authPresentEvents <- authPresentEvent{window, p.frames, previous, now}:
	default:
	}
}
