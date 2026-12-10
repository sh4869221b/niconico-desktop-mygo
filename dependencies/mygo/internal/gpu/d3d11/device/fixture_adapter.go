//go:build windows && mygo_ffmpeg_gpu

package device

import (
	"fmt"
	"syscall"
	"unsafe"
)

type FixtureAdapter struct {
	Name           string
	Vendor, Device uint32
	LUID           uint64
	Software       bool
}

var createFixtureDXGIFactory = syscall.NewLazyDLL(SystemDir() + `\dxgi.dll`).NewProc("CreateDXGIFactory1")

type fixtureGUID struct {
	a    uint32
	b, c uint16
	d    [8]byte
}

var (
	fixtureFactoryIID    = fixtureGUID{0x770aae78, 0xf26f, 0x4dba, [8]byte{0xa8, 0x29, 0x25, 0x3c, 0x83, 0xd1, 0xb3, 0x87}}
	fixtureDXGIDeviceIID = fixtureGUID{0x54ec77fa, 0x1377, 0x44e6, [8]byte{0x8c, 0x32, 0x88, 0xfd, 0x5f, 0x44, 0xc8, 0x4c}}
	fixtureAdapterIID    = fixtureGUID{0x29038f61, 0x3839, 0x4626, [8]byte{0x91, 0xfd, 0x08, 0x68, 0x79, 0x01, 0x1a, 0x05}}
)

func FixtureAdapterAt(index uint32) (FixtureAdapter, error) {
	var factory uintptr
	hr, _, _ := createFixtureDXGIFactory.Call(uintptr(unsafe.Pointer(&fixtureFactoryIID)), uintptr(unsafe.Pointer(&factory)))
	if int32(hr) < 0 {
		return FixtureAdapter{}, fmt.Errorf("CreateDXGIFactory1: 0x%08X", uint32(hr))
	}
	defer deviceCall(factory, 2)
	var adapter uintptr
	// IDXGIFactory1::EnumAdapters1, whose ordinals match EnumAdapters.
	hr = deviceCall(factory, 12, uintptr(index), uintptr(unsafe.Pointer(&adapter)))
	if int32(hr) < 0 {
		return FixtureAdapter{}, fmt.Errorf("DXGI adapter %d: 0x%08X", index, uint32(hr))
	}
	defer deviceCall(adapter, 2)
	return fixtureAdapterDesc(adapter)
}

func FixtureDeviceAdapter(d3d uintptr) (FixtureAdapter, error) {
	var dxgi uintptr
	hr := deviceCall(d3d, 0, uintptr(unsafe.Pointer(&fixtureDXGIDeviceIID)), uintptr(unsafe.Pointer(&dxgi)))
	if int32(hr) < 0 {
		return FixtureAdapter{}, fmt.Errorf("IDXGIDevice: 0x%08X", uint32(hr))
	}
	defer deviceCall(dxgi, 2)
	var adapter, adapter1 uintptr
	hr = deviceCall(dxgi, 7, uintptr(unsafe.Pointer(&adapter)))
	if int32(hr) < 0 {
		return FixtureAdapter{}, fmt.Errorf("IDXGIDevice::GetAdapter: 0x%08X", uint32(hr))
	}
	defer deviceCall(adapter, 2)
	hr = deviceCall(adapter, 0, uintptr(unsafe.Pointer(&fixtureAdapterIID)), uintptr(unsafe.Pointer(&adapter1)))
	if int32(hr) < 0 {
		return FixtureAdapter{}, fmt.Errorf("IDXGIAdapter1: 0x%08X", uint32(hr))
	}
	defer deviceCall(adapter1, 2)
	return fixtureAdapterDesc(adapter1)
}

func fixtureAdapterDesc(adapter uintptr) (FixtureAdapter, error) {
	var desc struct {
		name                                [128]uint16
		vendor, device, subsystem, revision uint32
		video, system, shared               uintptr
		luidLow, luidHigh, flags            uint32
	}
	hr := deviceCall(adapter, 10, uintptr(unsafe.Pointer(&desc)))
	if int32(hr) < 0 {
		return FixtureAdapter{}, fmt.Errorf("IDXGIAdapter1::GetDesc1: 0x%08X", uint32(hr))
	}
	// DXGI can expose Basic Render Driver as the primary adapter with
	// DXGI_ADAPTER_FLAG_SOFTWARE unset if the display driver is unavailable.
	const softwareFlag, microsoftVendor, basicRenderDevice = 2, 0x1414, 0x008c
	software := desc.flags&softwareFlag != 0 || (desc.vendor == microsoftVendor && desc.device == basicRenderDevice)
	return FixtureAdapter{syscall.UTF16ToString(desc.name[:]), desc.vendor, desc.device,
		uint64(desc.luidHigh)<<32 | uint64(desc.luidLow), software}, nil
}
