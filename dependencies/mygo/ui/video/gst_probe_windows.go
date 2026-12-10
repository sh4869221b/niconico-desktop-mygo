//go:build windows && amd64 && mygo_gstreamer_probe

package video

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

func gstLibraries() ([5]uintptr, error) {
	var libs [5]uintptr
	root := os.Getenv("NICONICO_MYGO_GST_ROOT")
	if root == "" || !filepath.IsAbs(root) {
		return libs, errors.New("GStreamer probe requires an absolute installed runtime root")
	}
	bin := filepath.Join(root, "bin")
	directory, err := syscall.UTF16PtrFromString(bin)
	if err != nil {
		return libs, errors.New("invalid GStreamer runtime root")
	}
	kernel := syscall.NewLazyDLL("kernel32.dll")
	// This process is the isolated probe. Later plugin loads also need
	// to resolve DLL dependencies from the same runtime's bin directory.
	const defaultDirs = 0x1000
	add := kernel.NewProc("AddDllDirectory")
	set := kernel.NewProc("SetDefaultDllDirectories")
	if err := add.Find(); err != nil {
		return libs, err
	}
	if err := set.Find(); err != nil {
		return libs, err
	}
	cookie, _, err := add.Call(uintptr(unsafe.Pointer(directory)))
	if cookie == 0 {
		return libs, fmt.Errorf("register probe runtime DLL directory: %w", err)
	}
	if ok, _, err := set.Call(defaultDirs); ok == 0 {
		kernel.NewProc("RemoveDllDirectory").Call(cookie)
		return libs, fmt.Errorf("select safe probe DLL search directories: %w", err)
	}
	load := kernel.NewProc("LoadLibraryExW")
	for i, name := range []string{"gstreamer-1.0-0.dll", "gstapp-1.0-0.dll", "gstvideo-1.0-0.dll", "gobject-2.0-0.dll", "glib-2.0-0.dll"} {
		path, err := syscall.UTF16PtrFromString(filepath.Join(bin, name))
		if err != nil {
			return libs, errors.New("invalid GStreamer runtime root")
		}
		const loadDirAndDefaults = 0x0100 | defaultDirs
		h, _, err := load.Call(uintptr(unsafe.Pointer(path)), 0, loadDirAndDefaults)
		if h == 0 {
			return libs, fmt.Errorf("load GStreamer probe library %s: %w", name, err)
		}
		libs[i] = h
	}
	return libs, nil
}

func gstMemorySource([]byte) (int, string, error) {
	return -1, "", errors.New("GStreamer Windows probe supports only the synthetic loopback stream")
}

func gstCloseMemorySource(int) {}
