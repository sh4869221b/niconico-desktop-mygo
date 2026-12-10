//go:build mygo_experiment_mpv

package device

import (
	"fmt"
	"sync"
	"syscall"
	"unsafe"
)

const TraceMPVSurface = true

var (
	iidDXGIDevice   = syscall.GUID{Data1: 0x54ec77fa, Data2: 0x1377, Data3: 0x44e6, Data4: [8]byte{0x8c, 0x32, 0x88, 0xfd, 0x5f, 0x44, 0xc8, 0x4c}}
	iidDXGIAdapter1 = syscall.GUID{Data1: 0x29038f61, Data2: 0x3839, Data3: 0x4626, Data4: [8]byte{0x91, 0xfd, 0x08, 0x68, 0x79, 0x01, 0x1a, 0x05}}
)

func adapter1(dev uintptr) (uintptr, error) {
	var dxgi, adapter, out uintptr
	if int32(deviceCall(dev, 0, uintptr(unsafe.Pointer(&iidDXGIDevice)), uintptr(unsafe.Pointer(&dxgi)))) < 0 {
		return 0, fmt.Errorf("fixture: IDXGIDevice unavailable")
	}
	defer deviceCall(dxgi, 2)
	if int32(deviceCall(dxgi, 7, uintptr(unsafe.Pointer(&adapter)))) < 0 {
		return 0, fmt.Errorf("fixture: GetAdapter failed")
	}
	defer deviceCall(adapter, 2)
	if int32(deviceCall(adapter, 0, uintptr(unsafe.Pointer(&iidDXGIAdapter1)), uintptr(unsafe.Pointer(&out)))) < 0 {
		return 0, fmt.Errorf("fixture: IDXGIAdapter1 unavailable")
	}
	return out, nil
}

func describeAdapter(adapter uintptr) MPVAdapter {
	var d struct {
		Description                             [128]uint16
		Vendor, Device, Subsystem, Revision     uint32
		VideoMemory, SystemMemory, SharedMemory uintptr
		Low, High, Flags                        uint32
	}
	if int32(deviceCall(adapter, 10, uintptr(unsafe.Pointer(&d)))) < 0 || d.Low == 0 && d.High == 0 {
		return MPVAdapter{}
	}
	return MPVAdapter{fmt.Sprintf("%08x%08x", d.High, d.Low), d.Vendor, d.Device, d.Flags&2 != 0}
}

func identifyDevice(dev uintptr) MPVAdapter {
	a, err := adapter1(dev)
	if err != nil {
		return MPVAdapter{}
	}
	defer deviceCall(a, 2)
	return describeAdapter(a)
}

// Keep the window device leased through playback. libmpv gets a distinct
// immediate context on that exact DXGI adapter (driver type UNKNOWN). Never
// select another adapter to make an unsupported hardware run pass.
func NewMPVOnWindowAdapter() (dev, ctx uintptr, lease *Lease, selected, producer MPVAdapter, err error) {
	lease, err = AcquireOnGPU()
	if err != nil {
		return
	}
	defer func() {
		if err != nil {
			lease.Release()
			lease = nil
		}
	}()
	a, err := adapter1(lease.Device)
	if err != nil {
		return
	}
	defer deviceCall(a, 2)
	selected = describeAdapter(a)
	if selected.LUID == "" {
		err = fmt.Errorf("fixture: unknown window adapter")
		return
	}
	// A software adapter or absence of video support can still exercise the
	// GPU API and the software negative control. The verdict checks the flags.
	levels := [...]uint32{0xb000, 0xa100, 0xa000}
	var hr uintptr
	for _, flags := range []uintptr{0x820, 0x20} {
		hr, _, _ = procD3D11CreateDevice.Call(a, 0, 0, flags, uintptr(unsafe.Pointer(&levels[0])), uintptr(len(levels)), 7,
			uintptr(unsafe.Pointer(&dev)), 0, uintptr(unsafe.Pointer(&ctx)))
		if int32(hr) >= 0 {
			producer = identifyDevice(dev)
			return
		}
	}
	err = fmt.Errorf("fixture: selected adapter D3D11 device HRESULT %#x", uint32(hr))
	return
}

// A watch belongs to one generated fixture. Each new imported texture reports
// its actual consumer only after OpenSharedResource1, SRV creation and AcquireSync.
type MPVConsumer struct {
	mu       sync.Mutex
	first    MPVAdapter
	conflict bool
}

var mpvSurfaceWatches sync.Map // synthetic surface ID -> *MPVConsumer, removed with its slot

func (w *MPVConsumer) Watch(id uint64) { mpvSurfaceWatches.Store(id, w) }
func ForgetMPVSurface(id uint64)       { mpvSurfaceWatches.Delete(id) }
func ObserveMPVSurface(dev uintptr, id uint64) {
	v, ok := mpvSurfaceWatches.Load(id)
	if !ok {
		return
	}
	w := v.(*MPVConsumer)
	a := identifyDevice(dev)
	w.mu.Lock()
	defer w.mu.Unlock()
	if a.LUID == "" || w.first.LUID != "" && a != w.first {
		w.conflict = true
	}
	if w.first.LUID == "" {
		w.first = a
	}
}
func (w *MPVConsumer) Snapshot() (MPVAdapter, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.first, w.conflict
}

// This is a single driver capability query on the chosen render device. The
// reported capability never substitutes for observing a decoded hardware frame.
func MPVH264NV12(dev uintptr) string {
	iid := syscall.GUID{Data1: 0x10ec4d5b, Data2: 0x975a, Data3: 0x4689, Data4: [8]byte{0xb9, 0xe4, 0xd0, 0xaa, 0xc3, 0x0f, 0xe3, 0x33}}
	profile := syscall.GUID{Data1: 0x1b81be68, Data2: 0xa0c7, Data3: 0x11d3, Data4: [8]byte{0xb9, 0x84, 0x00, 0xc0, 0x4f, 0x2e, 0x73, 0xc5}}
	var video uintptr
	hr := uint32(deviceCall(dev, 0, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&video))))
	if hr == 0x80004002 {
		return "no-video-interface"
	}
	if int32(hr) < 0 {
		return "unknown"
	}
	defer deviceCall(video, 2)
	var supported uint32
	hr = uint32(deviceCall(video, 13, uintptr(unsafe.Pointer(&profile)), 103, uintptr(unsafe.Pointer(&supported))))
	if hr == 0x80070057 || hr == 0 && supported == 0 {
		return "unsupported"
	}
	if hr != 0 {
		return "unknown"
	}
	return "supported"
}
