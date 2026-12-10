//go:build windows && amd64 && mygo_gstreamer_probe

package device

import (
	"fmt"
	"syscall"
	"unsafe"
)

type ProbeAdapter struct {
	Name          string
	LUID          int64
	Vendor, Model uint32
	Software      bool
}

// IdentifyProbeAdapter queries the adapter behind the actual D3D11 device.
func IdentifyProbeAdapter(device uintptr) (ProbeAdapter, error) {
	type guid struct {
		a    uint32
		b, c uint16
		d    [8]byte
	}
	dxgiDeviceID := guid{0x54ec77fa, 0x1377, 0x44e6, [8]byte{0x8c, 0x32, 0x88, 0xfd, 0x5f, 0x44, 0xc8, 0x4c}}
	adapter1ID := guid{0x29038f61, 0x3839, 0x4626, [8]byte{0x91, 0xfd, 0x08, 0x68, 0x79, 0x01, 0x1a, 0x05}}
	const qi, release, getAdapter, getDesc1 = 0, 2, 7, 10
	var dxgi, adapter, adapter1 uintptr
	if hr := deviceCall(device, qi, uintptr(unsafe.Pointer(&dxgiDeviceID)), uintptr(unsafe.Pointer(&dxgi))); hr != 0 {
		return ProbeAdapter{}, fmt.Errorf("query DXGI device: %#08x", uint32(hr))
	}
	defer deviceCall(dxgi, release)
	if hr := deviceCall(dxgi, getAdapter, uintptr(unsafe.Pointer(&adapter))); hr != 0 {
		return ProbeAdapter{}, fmt.Errorf("get DXGI adapter: %#08x", uint32(hr))
	}
	defer deviceCall(adapter, release)
	if hr := deviceCall(adapter, qi, uintptr(unsafe.Pointer(&adapter1ID)), uintptr(unsafe.Pointer(&adapter1))); hr != 0 {
		return ProbeAdapter{}, fmt.Errorf("query DXGI adapter1: %#08x", uint32(hr))
	}
	defer deviceCall(adapter1, release)
	var d struct {
		Description                                   [128]uint16
		Vendor, Model, Subsystem, Rev                 uint32
		DedicatedVideo, DedicatedSystem, SharedSystem uintptr
		LUIDLow, LUIDHigh, Flags                      uint32
	}
	if hr := deviceCall(adapter1, getDesc1, uintptr(unsafe.Pointer(&d))); hr != 0 {
		return ProbeAdapter{}, fmt.Errorf("get DXGI adapter description: %#08x", uint32(hr))
	}
	return ProbeAdapter{
		Name:   syscall.UTF16ToString(d.Description[:]),
		LUID:   int64(uint64(d.LUIDHigh)<<32 | uint64(d.LUIDLow)),
		Vendor: d.Vendor, Model: d.Model, Software: d.Flags&2 != 0,
	}, nil
}
