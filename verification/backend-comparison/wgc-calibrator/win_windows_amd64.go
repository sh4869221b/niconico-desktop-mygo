package main

import (
	"fmt"
	"path/filepath"
	"syscall"
	"unsafe"
)

const (
	bgra8           = 87 // DXGI_FORMAT_B8G8R8A8_UNORM
	wasStillDrawing = 0x887a000a

	deviceCreateTexture2D = 5
	deviceCreateQuery     = 24
	contextMap            = 14
	contextUnmap          = 15
	contextEnd            = 28
	contextGetData        = 29
	contextCopyRegion     = 46
	contextUpdate         = 48
	contextFlush          = 111
	swapPresent           = 8
	swapGetBuffer         = 9
)

var (
	kernel           = syscall.NewLazyDLL("kernel32.dll")
	frequencyProc    = kernel.NewProc("QueryPerformanceFrequency")
	tickProc         = kernel.NewProc("QueryPerformanceCounter")
	systemDir        = systemDirectory()
	user             = syscall.NewLazyDLL(filepath.Join(systemDir, "user32.dll"))
	d3d              = syscall.NewLazyDLL(filepath.Join(systemDir, "d3d11.dll"))
	combase          = syscall.NewLazyDLL(filepath.Join(systemDir, "combase.dll"))
	registerClass    = user.NewProc("RegisterClassExW")
	defWindowProc    = user.NewProc("DefWindowProcW")
	createWindow     = user.NewProc("CreateWindowExW")
	showWindow       = user.NewProc("ShowWindow")
	isWindow         = user.NewProc("IsWindow")
	isWindowVisible  = user.NewProc("IsWindowVisible")
	isIconic         = user.NewProc("IsIconic")
	destroyWindow    = user.NewProc("DestroyWindow")
	getClientRect    = user.NewProc("GetClientRect")
	peekMessage      = user.NewProc("PeekMessageW")
	dispatchMessage  = user.NewProc("DispatchMessageW")
	translateMessage = user.NewProc("TranslateMessage")
	setDPIContext    = user.NewProc("SetProcessDpiAwarenessContext")
	createDevice     = d3d.NewProc("D3D11CreateDevice")
	iidTexture       = guid(0x6f15aaf2, 0xd208, 0x4e89, 0x9ab4489535d34f9c)
	iidDXGIDevice    = guid(0x54ec77fa, 0x1377, 0x44e6, 0x8c3288fd5f44c84c)
	iidDXGIFactory2  = guid(0x50c83a1c, 0xe072, 0x4c48, 0x87b03630fa36a6d0)
	iidClosable      = guid(0x30d5a829, 0x7fa4, 0x4026, 0x83bbd75bae4ea99e)
)

func systemDirectory() string {
	var path [32768]uint16
	n, _, err := kernel.NewProc("GetSystemDirectoryW").Call(uintptr(unsafe.Pointer(&path[0])), uintptr(len(path)))
	if n == 0 || n >= uintptr(len(path)) {
		panic(err)
	}
	return syscall.UTF16ToString(path[:n])
}

func guid(a uint32, b, c uint16, tail uint64) syscall.GUID {
	g := syscall.GUID{Data1: a, Data2: b, Data3: c}
	for i := range g.Data4 {
		g.Data4[i] = byte(tail >> (56 - i*8))
	}
	return g
}

// This diagnostic targets the Windows x64 ABI. Use the public SDK vtables
// for these COM interfaces. Retain Go arguments used by the syscall.
//
//go:uintptrescapes
func vcall(obj uintptr, slot int, args ...uintptr) uint32 {
	// obj is an interface pointer returned by the Windows ABI, outside the
	// Go heap. Its first field points to the interface's vtable.
	native := *(*unsafe.Pointer)(unsafe.Pointer(&obj))
	vtable := *(**[128]uintptr)(native)
	method := vtable[slot]
	parameters := [12]uintptr{obj}
	copy(parameters[1:], args)
	result, _, _ := syscall.SyscallN(method, parameters[:len(args)+1]...)
	return uint32(result)
}

func hr(stage string, code uint32) error {
	if int32(code) < 0 {
		return fmt.Errorf("%s: HRESULT 0x%08x", stage, code)
	}
	return nil
}

func release(obj uintptr) {
	if obj != 0 {
		vcall(obj, 2)
	}
}

func query(stage string, obj uintptr, iid *syscall.GUID) (uintptr, error) {
	var out uintptr
	err := hr(stage, vcall(obj, 0, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out))))
	return out, err
}

func closeObject(stage string, ptr uintptr) error {
	obj, err := query(stage+" IClosable", ptr, &iidClosable)
	if err != nil {
		return err
	}
	defer release(obj)
	return hr(stage, vcall(obj, 6))
}

func readCounter(proc *syscall.LazyProc) int64 {
	var count int64
	ok, _, _ := proc.Call(uintptr(unsafe.Pointer(&count)))
	if ok == 0 {
		return 0
	}
	return count
}

func tick() int64 { return readCounter(tickProc) }

type winClass struct {
	Size, Style                        uint32
	WndProc                            uintptr
	ClassExtra, WindowExtra            int32
	Instance, Icon, Cursor, Background uintptr
	Menu, Class                        *uint16
	SmallIcon                          uintptr
}

func calibrationWindow() (uintptr, error) {
	// Process-local only. DPI virtualization would otherwise make the
	// fixed texture and the WGC pixel coordinates disagree.
	if ok, _, e := setDPIContext.Call(^uintptr(3)); ok == 0 {
		return 0, fmt.Errorf("set process DPI awareness: %w", e)
	}
	name, _ := syscall.UTF16PtrFromString("MyGoSyntheticWGC")
	title, _ := syscall.UTF16PtrFromString("MyGo WGC calibration (synthetic)")
	instance, _, _ := kernel.NewProc("GetModuleHandleW").Call(0)
	wndProc := syscall.NewCallback(func(hwnd, message, wparam, lparam uintptr) uintptr {
		result, _, _ := defWindowProc.Call(hwnd, message, wparam, lparam)
		return result
	})
	class := winClass{WndProc: wndProc, Instance: instance, Class: name}
	class.Size = uint32(unsafe.Sizeof(class))
	if result, _, e := registerClass.Call(uintptr(unsafe.Pointer(&class))); result == 0 {
		return 0, fmt.Errorf("register fixture window: %w", e)
	}
	hwnd, _, e := createWindow.Call(0, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(title)),
		0x80000000, 80, 80, width, height, 0, 0, instance, 0) // WS_POPUP
	if hwnd == 0 {
		return 0, fmt.Errorf("create fixture window: %w", e)
	}
	showWindow.Call(hwnd, 5)
	return hwnd, nil
}

func pump(hwnd uintptr) bool {
	var message struct {
		Window         uintptr
		Message        uint32
		Wparam, Lparam uintptr
		Time           uint32
		X, Y           int32
		Private        uint32
	}
	for {
		pending, _, _ := peekMessage.Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0, 1)
		if pending == 0 {
			break
		}
		translateMessage.Call(uintptr(unsafe.Pointer(&message)))
		dispatchMessage.Call(uintptr(unsafe.Pointer(&message)))
	}
	visible, _, _ := isWindowVisible.Call(hwnd)
	minimized, _, _ := isIconic.Call(hwnd)
	var rect [4]int32
	ok, _, _ := getClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rect[0])))
	return visible != 0 && minimized == 0 && ok != 0 && rect == [4]int32{0, 0, width, height}
}

func hardwareDevice(stage string) (device, context uintptr, err error) {
	// Hardware adapter, BGRA support, D3D11 SDK version.
	result, _, _ := createDevice.Call(0, 1, 0, 0x20, 0, 0, 7,
		uintptr(unsafe.Pointer(&device)), 0, uintptr(unsafe.Pointer(&context)))
	return device, context, hr(stage+" D3D11CreateDevice", uint32(result))
}

type producer struct{ device, context, swap, back uintptr }

func makeProducer(window uintptr) (p producer, err error) {
	p.device, p.context, err = hardwareDevice("producer")
	if err == nil {
		p.swap, err = ownWindowSwap(p.device, window)
	}
	if err == nil {
		err = hr("swap chain GetBuffer", vcall(p.swap, swapGetBuffer, 0,
			uintptr(unsafe.Pointer(&iidTexture)), uintptr(unsafe.Pointer(&p.back))))
	}
	if err != nil {
		p.close()
	}
	return p, err
}

func ownWindowSwap(device, window uintptr) (uintptr, error) {
	dxgi, err := query("producer IDXGIDevice", device, &iidDXGIDevice)
	if err != nil {
		return 0, err
	}
	defer release(dxgi)
	var adapter, factory, swap uintptr
	if err := hr("IDXGIDevice.GetAdapter", vcall(dxgi, 7, uintptr(unsafe.Pointer(&adapter)))); err != nil {
		return 0, err
	}
	defer release(adapter)
	if err := hr("adapter IDXGIFactory2", vcall(adapter, 6, uintptr(unsafe.Pointer(&iidDXGIFactory2)), uintptr(unsafe.Pointer(&factory)))); err != nil {
		return 0, err
	}
	defer release(factory)
	if err := hr("disable Alt+Enter for fixture window", vcall(factory, 8, window, 2)); err != nil {
		return 0, err
	}
	// DXGI_SWAP_CHAIN_DESC1: windowed flip sequential, BGRA, 2 buffers.
	desc := [12]uint32{width, height, bgra8, 0, 1, 0, 0x20, 2, 0, 3, 3, 0}
	err = hr("CreateSwapChainForHwnd", vcall(factory, 15, device, window, uintptr(unsafe.Pointer(&desc)), 0, 0,
		uintptr(unsafe.Pointer(&swap))))
	return swap, err
}

func (p producer) close() {
	release(p.back)
	release(p.swap)
	release(p.context)
	release(p.device)
}

func (p producer) submit(pixels []uint32, event uintptr) int64 {
	vcall(p.context, contextUpdate, p.back, 0, 0, uintptr(unsafe.Pointer(&pixels[0])), width*4, 0)
	if event != 0 {
		vcall(p.context, contextEnd, event)
	}
	return tick()
}

func (p producer) present() attempt {
	a := attempt{Enter: tick()}
	a.HRESULT = vcall(p.swap, swapPresent, 1, 0)
	a.Return = tick()
	return a
}

func (p producer) event() (uintptr, error) {
	var event uintptr
	var desc [2]uint32 // D3D11_QUERY_EVENT = 0
	err := hr("CreateQuery EVENT", vcall(p.device, deviceCreateQuery,
		uintptr(unsafe.Pointer(&desc)), uintptr(unsafe.Pointer(&event))))
	return event, err
}

func (p producer) finished(event uintptr) bool {
	var done uint32
	return vcall(p.context, contextGetData, event, uintptr(unsafe.Pointer(&done)), 4, 1) == 0 && done != 0
}
