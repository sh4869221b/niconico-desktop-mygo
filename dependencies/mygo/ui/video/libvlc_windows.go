//go:build mygo_libvlc && (amd64 || arm64)

package video

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"
)

func loadVLC(directory string, d *vlcStartup) (func(string) (uintptr, error), func(), error) {
	if !filepath.IsAbs(directory) {
		return nil, nil, errors.New("LibVLC: specify an absolute path to the VLC installation")
	}
	if d != nil {
		bundle := fmt.Sprintf("dll=%t core-dll=%t plugins=%t http=%t adaptive=%t ts=%t vmem=%t plugin-env=%t",
			vlcBundleEntry(directory, "libvlc.dll", false),
			vlcBundleEntry(directory, "libvlccore.dll", false),
			vlcBundleEntry(directory, "plugins", true),
			vlcBundleEntry(directory, "plugins/access/libhttp_plugin.dll", false),
			vlcBundleEntry(directory, "plugins/demux/libadaptive_plugin.dll", false),
			vlcBundleEntry(directory, "plugins/demux/libts_plugin.dll", false),
			vlcBundleEntry(directory, "plugins/video_output/libvmem_plugin.dll", false),
			os.Getenv("VLC_PLUGIN_PATH") != "")
		d.update(func(s *vlcStartupStatus) { s.bundle = bundle })
	}
	for _, name := range []string{"libvlc.dll", "libvlccore.dll", "plugins"} {
		info, err := os.Stat(filepath.Join(directory, name))
		if err != nil || info.IsDir() != (name == "plugins") {
			return nil, nil, errors.New("LibVLC: libvlc.dll, libvlccore.dll and plugins must come from the same VLC installation")
		}
	}
	path, err := syscall.UTF16PtrFromString(filepath.Join(directory, "libvlc.dll"))
	if err != nil {
		return nil, nil, err
	}
	const searchDLLLoadDir, searchSystem32 = 0x100, 0x800
	kernel := syscall.NewLazyDLL("kernel32.dll")
	proc := kernel.NewProc("LoadLibraryExW")
	d.step("dll-load")
	handle, _, loadErr := proc.Call(uintptr(unsafe.Pointer(path)), 0, searchDLLLoadDir|searchSystem32)
	runtime.KeepAlive(path)
	if handle == 0 {
		if code, ok := loadErr.(syscall.Errno); ok {
			d.update(func(s *vlcStartupStatus) { s.win32 = uint32(code) })
		}
		return nil, nil, loadErr
	}
	var coreHandle syscall.Handle
	if d != nil {
		d.step("core-check")
		var core string
		coreHandle, core = vlcWindowsCore(kernel, filepath.Join(directory, "libvlccore.dll"))
		d.update(func(s *vlcStartupStatus) { s.core = core })
	}
	dll := syscall.Handle(handle)
	return func(name string) (uintptr, error) {
		if name == "module_exists" && coreHandle != 0 {
			return syscall.GetProcAddress(coreHandle, name)
		}
		return syscall.GetProcAddress(dll, name)
	}, func() { _ = syscall.FreeLibrary(dll) }, nil
}

func vlcBundleEntry(directory, name string, directoryExpected bool) bool {
	info, err := os.Stat(filepath.Join(directory, name))
	return err == nil && info.IsDir() == directoryExpected
}

func vlcWindowsCore(kernel *syscall.LazyDLL, expected string) (syscall.Handle, string) {
	name, _ := syscall.UTF16PtrFromString("libvlccore.dll")
	handle, _, _ := kernel.NewProc("GetModuleHandleW").Call(uintptr(unsafe.Pointer(name)))
	runtime.KeepAlive(name)
	if handle == 0 {
		return 0, "unknown"
	}
	var path [4096]uint16
	n, _, _ := kernel.NewProc("GetModuleFileNameW").Call(handle, uintptr(unsafe.Pointer(&path[0])), uintptr(len(path)))
	runtime.KeepAlive(&path)
	if n == 0 || n >= uintptr(len(path)) {
		return 0, "unknown"
	}
	actual, actualErr := os.Stat(syscall.UTF16ToString(path[:n]))
	want, wantErr := os.Stat(expected)
	if actualErr != nil || wantErr != nil {
		return 0, "unknown"
	}
	if os.SameFile(actual, want) {
		return syscall.Handle(handle), "match"
	}
	return 0, "different"
}
