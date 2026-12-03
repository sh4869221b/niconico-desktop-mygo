//go:build mygo_mf_threadtime

package main

import (
	"encoding/json"
	"errors"
	"os"
	"syscall"
	"time"
	"unsafe"
)

var loginTiming struct {
	markers       loginMarkers
	file          *os.File
	delay         time.Duration
	deferPeriodic bool
	hz            int64
}
var loginKernel = syscall.NewLazyDLL("kernel32.dll")
var loginCounter = loginKernel.NewProc("QueryPerformanceCounter")

func readLoginQPC(proc *syscall.LazyProc) int64 {
	var ticks int64
	if ok, _, _ := proc.Call(uintptr(unsafe.Pointer(&ticks))); ok == 0 {
		return 0
	}
	return ticks
}

func configureLoginTiming() error {
	path := os.Getenv("MYGO_MF_LOGIN_REPORT")
	phase := os.Getenv("MYGO_MF_LOGIN_PHASE_SECONDS")
	mode := os.Getenv("MYGO_MF_LOGIN_DEFER")
	if mode != "" && mode != "0" && mode != "1" {
		return errors.New("login deferral must be 0 or 1")
	}
	if path == "" {
		if phase != "" || mode != "" {
			return errors.New("login timing report required for phase control")
		}
		return nil
	}
	delay, err := loginPhase(phase)
	if err != nil {
		return err
	}
	loginTiming.hz = readLoginQPC(loginKernel.NewProc("QueryPerformanceFrequency"))
	if loginTiming.hz <= 0 {
		return errors.New("login QPC unavailable")
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errors.New("cannot reserve new login timing report")
	}
	loginTiming.file, loginTiming.delay, loginTiming.deferPeriodic = f, delay, mode == "1"
	return nil
}
func deferPeriodicLogin() bool { return loginTiming.deferPeriodic }

func loginWatchDelay() time.Duration { return loginTiming.delay }

func markLogin(id uint64, stage uint8) uint64 {
	if loginTiming.file == nil {
		return 0
	}
	return loginTiming.markers.add(id, stage, readLoginQPC(loginCounter))
}

func finishLoginTiming() error {
	if loginTiming.file == nil {
		return nil
	}
	m := &loginTiming.markers
	m.mu.Lock()
	defer m.mu.Unlock()
	err := json.NewEncoder(loginTiming.file).Encode(struct {
		QPCHz        int64
		PhaseSeconds int
		Dropped      int
		Rows         []loginMarker
		DeferredMode bool
	}{loginTiming.hz, int(loginTiming.delay / time.Second), m.dropped, m.rows[:m.used], loginTiming.deferPeriodic})
	closeErr := loginTiming.file.Close()
	if err != nil || closeErr != nil {
		return errors.New("cannot write login timing report")
	}
	return nil
}
