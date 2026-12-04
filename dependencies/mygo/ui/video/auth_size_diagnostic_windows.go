//go:build windows && amd64 && !mygo_nowebview && mygo_auth_sta_diagnostic

package video

import (
	"log"
	"os"
	"sync/atomic"
	"syscall"
	"unsafe"
)

var (
	authSizeEnabled = os.Getenv("MYGO_AUTH_STA") == "0" || os.Getenv("MYGO_AUTH_STA") == "1"
	authSizeBudget  atomic.Uint32
	authSizeQPC     = syscall.NewLazyDLL("kernel32.dll").NewProc("QueryPerformanceCounter")
)

func (e *mfEngine) recordAuthNativeSize(hr uintptr, w, h uint32) {
	if !authSizeEnabled || authSizeBudget.Load() >= 64 || (int(w) == e.w && int(h) == e.h) {
		return
	}
	if authSizeBudget.Add(1) > 64 {
		return
	}
	var qpc int64
	authSizeQPC.Call(uintptr(unsafe.Pointer(&qpc)))
	if hr != 0 {
		w, h = 0, 0
	}
	go log.Printf("auth_mf_size %d %d %d", qpc, w, h)
}
