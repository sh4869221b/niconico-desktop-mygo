//go:build mygo_frameserver && !mygo_measure58

package device

import (
	"fmt"
	"syscall"
	"unsafe"
)

// NewForVideoOnGPU requires a hardware D3D11 device with video support.
// Media Foundation can still select a software decoder on this device.
func NewForVideoOnGPU() (device, context uintptr, software bool, err error) {
	return create(videoSupport, hardware)
}

// VideoAdapter identifies the adapter of a device, in the order used in
// WDDM GPU Engine instance names (high LUID word, then low word).
type VideoAdapter struct {
	LUID     string `json:"luid"`
	VendorID uint32 `json:"vendor_id"`
	DeviceID uint32 `json:"device_id"`
	Software bool   `json:"software"`
}

type adapterDesc struct {
	Description                                                     [128]uint16
	VendorID, DeviceID, SubSysID, Revision                          uint32
	DedicatedVideoMemory, DedicatedSystemMemory, SharedSystemMemory uintptr
	LUIDLow, LUIDHigh                                               uint32
}

var iidDXGIDevice = syscall.GUID{Data1: 0x54ec77fa, Data2: 0x1377, Data3: 0x44e6,
	Data4: [8]byte{0x8c, 0x32, 0x88, 0xfd, 0x5f, 0x44, 0xc8, 0x4c}}

func VideoAdapterOf(d3d uintptr, software bool) VideoAdapter {
	result := VideoAdapter{Software: software}
	var dxgi, adapter uintptr
	const queryInterface, release, getAdapter, getDesc = 0, 2, 7, 8
	if int32(deviceCall(d3d, queryInterface, uintptr(unsafe.Pointer(&iidDXGIDevice)), uintptr(unsafe.Pointer(&dxgi)))) < 0 {
		return result
	}
	defer deviceCall(dxgi, release)
	if int32(deviceCall(dxgi, getAdapter, uintptr(unsafe.Pointer(&adapter)))) < 0 {
		return result
	}
	defer deviceCall(adapter, release)
	var desc adapterDesc
	if int32(deviceCall(adapter, getDesc, uintptr(unsafe.Pointer(&desc)))) >= 0 {
		result.LUID = fmt.Sprintf("0x%08x_0x%08x", desc.LUIDHigh, desc.LUIDLow)
		result.VendorID, result.DeviceID = desc.VendorID, desc.DeviceID
	}
	return result
}
