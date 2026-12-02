//go:build windows

package naturalobs

import (
	"syscall"
	"unsafe"
)

var k32 = syscall.NewLazyDLL("kernel32.dll")
var procThreadTimes = k32.NewProc("GetThreadTimes")
var procThreadID = k32.NewProc("GetCurrentThreadId")

// The locked UI pump is the only caller. Static native buffers keep CPU reads
// off the per-submit allocation path. Windows writes the four FILETIMEs here.
var cpuFiles [4]syscall.Filetime
var cpuArgs = [...]uintptr{
	^uintptr(1), // GetCurrentThread pseudo-handle, (HANDLE)-2
	uintptr(unsafe.Pointer(&cpuFiles[0])), uintptr(unsafe.Pointer(&cpuFiles[1])),
	uintptr(unsafe.Pointer(&cpuFiles[2])), uintptr(unsafe.Pointer(&cpuFiles[3])),
}

func currentID() uint32 { id, _, _ := syscall.SyscallN(procThreadID.Addr()); return uint32(id) }
func threadTime() (int64, int64) {
	ok, _, _ := syscall.SyscallN(procThreadTimes.Addr(), cpuArgs[:]...)
	if ok == 0 {
		return -1, -1
	}
	k, u := cpuFiles[2], cpuFiles[3]
	return int64(k.HighDateTime)<<32 | int64(k.LowDateTime), int64(u.HighDateTime)<<32 | int64(u.LowDateTime)
}
