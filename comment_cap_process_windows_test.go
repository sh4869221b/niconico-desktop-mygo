//go:build mygo_comment_budget

package main

import (
	"syscall"
	"unsafe"
)

var auditProcessMemory = syscall.NewLazyDLL("psapi.dll").NewProc("GetProcessMemoryInfo")

func auditWorkingSet() uint64 {
	var counters struct {
		size, faults                                                                                                 uint32
		peakWorkingSet, workingSet, peakPagedPool, pagedPool, peakNonPagedPool, nonPagedPool, pagefile, peakPagefile uintptr
	}
	counters.size = uint32(unsafe.Sizeof(counters))
	process, err := syscall.GetCurrentProcess()
	if err != nil {
		return 0
	}
	ok, _, _ := auditProcessMemory.Call(uintptr(process), uintptr(unsafe.Pointer(&counters)), uintptr(counters.size))
	if ok == 0 {
		return 0
	}
	return uint64(counters.workingSet)
}
