//go:build mygo_measure58 && (amd64 || arm64)

package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

func fixtureChildren() (map[uint32]string, error) {
	snapshot, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer syscall.CloseHandle(snapshot)
	entry := syscall.ProcessEntry32{Size: uint32(unsafe.Sizeof(syscall.ProcessEntry32{}))}
	type process struct {
		id   uint32
		name string
	}
	byParent := make(map[uint32][]process)
	for err := syscall.Process32First(snapshot, &entry); ; err = syscall.Process32Next(snapshot, &entry) {
		if errors.Is(err, syscall.ERROR_NO_MORE_FILES) {
			break
		}
		if err != nil {
			return nil, err
		}
		byParent[entry.ParentProcessID] = append(byParent[entry.ParentProcessID], process{
			entry.ProcessID, strings.ToLower(syscall.UTF16ToString(entry.ExeFile[:])),
		})
	}
	children := make(map[uint32]string)
	root := uint32(os.Getpid())
	queue := []uint32{root}
	for len(queue) != 0 {
		parent := queue[0]
		queue = queue[1:]
		for _, child := range byParent[parent] {
			if _, seen := children[child.id]; seen || child.id == root {
				continue
			}
			children[child.id] = child.name
			queue = append(queue, child.id)
		}
	}
	return children, nil
}

func fixtureFFmpegChildren(children map[uint32]string) int {
	count := 0
	for _, name := range children {
		if name == "ffmpeg.exe" || name == "ffprobe.exe" {
			count++
		}
	}
	return count
}

var fixtureGetProcessMemoryInfo = syscall.NewLazyDLL("kernel32.dll").NewProc("K32GetProcessMemoryInfo")

// PROCESS_MEMORY_COUNTERS from the Windows SDK, including pointer-sized SIZE_Ts.
type fixtureProcessMemory struct {
	size, faults                                                                                                 uint32
	peakWorkingSet, workingSet, peakPagedPool, pagedPool, peakNonPagedPool, nonPagedPool, pagefile, peakPagefile uintptr
}

func fixtureProcessUsage(pid uint32) (time.Duration, uint64, error) {
	const processVMRead = 0x0010
	h, err := syscall.OpenProcess(syscall.PROCESS_QUERY_INFORMATION|processVMRead, false, pid)
	if err != nil {
		return 0, 0, err
	}
	defer syscall.CloseHandle(h)
	var created, exited, kernel, user syscall.Filetime
	if err := syscall.GetProcessTimes(h, &created, &exited, &kernel, &user); err != nil {
		return 0, 0, err
	}
	mem := fixtureProcessMemory{size: uint32(unsafe.Sizeof(fixtureProcessMemory{}))}
	if ok, _, err := fixtureGetProcessMemoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&mem)), uintptr(mem.size)); ok == 0 {
		return 0, 0, err
	}
	ticks := func(ft syscall.Filetime) uint64 { return uint64(ft.HighDateTime)<<32 | uint64(ft.LowDateTime) }
	return time.Duration(ticks(kernel)+ticks(user)) * 100, uint64(mem.workingSet), nil
}

type fixtureMeasurement struct {
	started       time.Time
	firstPosition time.Duration
	firstCPU      map[uint32]time.Duration
	samples       int
	peakBytes     uint64
	written       bool
}

func (m *fixtureMeasurement) sample(at time.Duration, children map[uint32]string, print func(string, ...any)) error {
	if at < 5*time.Second || m.written {
		return nil
	}
	procs := make(map[uint32]time.Duration, len(children)+1)
	var workingSet uint64
	children[uint32(os.Getpid())] = "fixture"
	for pid := range children {
		cpu, bytes, err := fixtureProcessUsage(pid)
		if err != nil {
			return fmt.Errorf("measure process set: %w", err)
		}
		procs[pid] = cpu
		workingSet += bytes
	}
	if m.firstCPU == nil {
		m.firstCPU, m.started, m.firstPosition = procs, time.Now(), at
		print("stage=measurement-start utc=%s media=%.3fs", m.started.UTC().Format(time.RFC3339Nano), at.Seconds())
	}
	if len(procs) != len(m.firstCPU) {
		return errors.New("process set changed during the measurement window")
	}
	var cpu, appCPU time.Duration
	for pid, total := range procs {
		initial, ok := m.firstCPU[pid]
		if !ok || total < initial {
			return errors.New("process set changed during the measurement window")
		}
		cpu += total - initial
		if pid == uint32(os.Getpid()) {
			appCPU = total - initial
		}
	}
	m.samples++
	m.peakBytes = max(m.peakBytes, workingSet)
	if at >= 15*time.Second {
		m.written = true
		print("stage=measurement-end utc=%s media_start=%.3fs media_end=%.3fs wall=%.3fs cpu=%.3fs app_cpu=%.3fs children_cpu=%.3fs peak_working_set_mib=%.1f processes=%d samples=%d",
			time.Now().UTC().Format(time.RFC3339Nano), m.firstPosition.Seconds(), at.Seconds(), time.Since(m.started).Seconds(), cpu.Seconds(), appCPU.Seconds(), (cpu - appCPU).Seconds(),
			float64(m.peakBytes)/(1<<20), len(procs), m.samples)
	}
	return nil
}
