package main

import (
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// The ordinary Go timer on Windows can advance in millisecond steps.
// Use the performance counter for short samples within this benchmark.
func replayClock(b testing.TB) func() time.Duration {
	kernel := syscall.NewLazyDLL("kernel32.dll")
	counter := kernel.NewProc("QueryPerformanceCounter").Addr()
	frequency := kernel.NewProc("QueryPerformanceFrequency").Addr()
	var hz, ticks int64
	if ok, _, err := syscall.SyscallN(frequency, uintptr(unsafe.Pointer(&hz))); ok == 0 || hz <= 0 {
		b.Fatal("QueryPerformanceFrequency", err)
	}
	read := func() int64 {
		if ok, _, err := syscall.SyscallN(counter, uintptr(unsafe.Pointer(&ticks))); ok == 0 {
			b.Fatal("QueryPerformanceCounter", err)
		}
		return ticks
	}
	epoch, ns := read(), float64(time.Second)/float64(hz)
	return func() time.Duration { return time.Duration(float64(read()-epoch) * ns) }
}
