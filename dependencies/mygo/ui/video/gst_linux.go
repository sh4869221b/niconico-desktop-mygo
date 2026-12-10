//go:build linux && !android && (amd64 || arm64)

package video

import (
	"fmt"
	"os"
	"runtime"
	"syscall"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/egoist/mygo/internal/media"
)

func newEngine(s source) (media.Engine, error) {
	return newGStreamerEngine(s, nil)
}

func gstLibraries() ([5]uintptr, error) {
	var libs [5]uintptr
	for i, name := range []string{"libgstreamer-1.0.so.0", "libgstapp-1.0.so.0", "libgstvideo-1.0.so.0", "libgobject-2.0.so.0", "libglib-2.0.so.0"} {
		h, err := purego.Dlopen(name, purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			return libs, fmt.Errorf("%w: %v", ErrUnsupported, err)
		}
		libs[i] = h
	}
	return libs, nil
}

func gstMemorySource(data []byte) (int, string, error) {
	fd, err := memfd(data)
	if err != nil {
		return -1, "", err
	}
	return fd, fmt.Sprintf("file:///proc/%d/fd/%d", os.Getpid(), fd), nil
}
func gstCloseMemorySource(fd int) { syscall.Close(fd) }

// memfd returns a file in memory holding data.
func memfd(data []byte) (int, error) {
	name := []byte("mygo-video\x00")
	fd, _, errno := syscall.Syscall(sysMemfdCreate, uintptr(unsafe.Pointer(&name[0])), 1 /* MFD_CLOEXEC */, 0)
	runtime.KeepAlive(name)
	if errno != 0 {
		return -1, fmt.Errorf("video: memfd_create: %w", errno)
	}
	f := os.NewFile(fd, "mygo-video")
	if _, err := f.Write(data); err != nil {
		f.Close()
		return -1, err
	}
	// The file stays open, as its descriptor; f must not close it when
	// collected.
	nfd, err := syscall.Dup(int(fd))
	f.Close()
	if err != nil {
		return -1, err
	}
	return nfd, nil
}
