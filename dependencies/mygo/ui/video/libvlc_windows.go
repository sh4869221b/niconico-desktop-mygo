//go:build mygo_libvlc && (amd64 || arm64)

package video

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"
)

func loadVLC(directory string) (func(string) (uintptr, error), func(), error) {
	if !filepath.IsAbs(directory) {
		return nil, nil, errors.New("LibVLC: specify an absolute path to the VLC installation")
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
	proc := syscall.NewLazyDLL("kernel32.dll").NewProc("LoadLibraryExW")
	handle, _, loadErr := proc.Call(uintptr(unsafe.Pointer(path)), 0, searchDLLLoadDir|searchSystem32)
	runtime.KeepAlive(path)
	if handle == 0 {
		return nil, nil, loadErr
	}
	dll := syscall.Handle(handle)
	return func(name string) (uintptr, error) {
		return syscall.GetProcAddress(dll, name)
	}, func() { _ = syscall.FreeLibrary(dll) }, nil
}
