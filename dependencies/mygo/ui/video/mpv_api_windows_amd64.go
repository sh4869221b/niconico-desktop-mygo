//go:build mygo_experiment_mpv

package video

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"github.com/egoist/mygo/internal/gpu/d3d11/device"
)

// ABI constants and layouts from mpv v0.42.0's ISC client.h and render.h.
const (
	mpvFormatString = 1
	mpvFormatFlag   = 3
	mpvFormatInt64  = 4
	mpvFormatDouble = 5

	mpvEventNone            = 0
	mpvEventShutdown        = 1
	mpvEventCommandReply    = 5
	mpvEventEndFile         = 7
	mpvEventPlaybackRestart = 21
	mpvEventPropertyChange  = 22
	mpvEventQueueOverflow   = 24
	mpvEndFileError         = 4

	mpvParamAPIType      = 1
	mpvParamD3D11Device  = 21
	mpvParamD3D11FBO     = 22
	mpvRenderUpdateFrame = 1
)

type mpvRenderParam struct {
	kind int32
	data unsafe.Pointer
}

type mpvEvent struct {
	id, status int32
	userdata   uint64
	data       unsafe.Pointer
}

type mpvEventProperty struct {
	name   *byte
	format int32
	data   unsafe.Pointer
}

type mpvEndFile struct{ reason, status int32 }

type mpvAPI struct {
	getPropertyAsync, renderInfo                                                           uintptr
	dll                                                                                    syscall.Handle
	create, initialize, terminate, version, setOption, command, observe, wakeup, waitEvent uintptr
	renderCreate, renderFree, renderWakeup, renderUpdate, render                           uintptr
}

func loadMPV(path string) (*mpvAPI, error) {
	if !filepath.IsAbs(path) || !strings.EqualFold(filepath.Base(path), "libmpv-2.dll") {
		return nil, fmt.Errorf("MYGO_LIBMPV_DLL には libmpv-2.dll の絶対パスが必要です")
	}
	// Leave the verified file open without write/delete sharing until LoadLibraryExW
	// has mapped it. Only the official x64 v0.42.0 LGPL payload is supported.
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, fmt.Errorf("libmpv: DLL パスを読み取れません")
	}
	file, err := syscall.CreateFile(name, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, fmt.Errorf("libmpv: official DLL unavailable")
	}
	src := os.NewFile(uintptr(file), "fixture-dll")
	defer src.Close()
	digest := sha256.New()
	if _, err := io.Copy(digest, src); err != nil || fmt.Sprintf("%x", digest.Sum(nil)) != "94fb87247732c59915cd59808bc582e843a71c22214b7b6c1e5563aa8149cef4" {
		return nil, fmt.Errorf("libmpv: unexpected DLL SHA-256")
	}
	// Resolve only from the explicitly selected directory and System32.
	const dllLoadDir, system32 = 0x100, 0x800
	load := syscall.NewLazyDLL(device.SystemDir() + `\kernel32.dll`).NewProc("LoadLibraryExW")
	handle, _, loadErr := load.Call(uintptr(unsafe.Pointer(name)), 0, dllLoadDir|system32)
	if handle == 0 {
		return nil, fmt.Errorf("libmpv: DLL を読み込めません (Windows %v)", loadErr)
	}
	a := &mpvAPI{dll: syscall.Handle(handle)}
	for _, sym := range []struct {
		name string
		dest *uintptr
	}{
		{"mpv_create", &a.create}, {"mpv_initialize", &a.initialize},
		{"mpv_terminate_destroy", &a.terminate}, {"mpv_client_api_version", &a.version},
		{"mpv_set_option_string", &a.setOption}, {"mpv_command_async", &a.command},
		{"mpv_observe_property", &a.observe}, {"mpv_set_wakeup_callback", &a.wakeup},
		{"mpv_wait_event", &a.waitEvent}, {"mpv_render_context_create", &a.renderCreate},
		{"mpv_render_context_free", &a.renderFree}, {"mpv_render_context_set_update_callback", &a.renderWakeup},
		{"mpv_render_context_update", &a.renderUpdate}, {"mpv_render_context_render", &a.render},
	} {
		*sym.dest, err = syscall.GetProcAddress(a.dll, sym.name)
		if err != nil {
			syscall.FreeLibrary(a.dll)
			return nil, fmt.Errorf("libmpv: %s がありません", sym.name)
		}
	}
	a.getPropertyAsync, _ = syscall.GetProcAddress(a.dll, "mpv_get_property_async")
	a.renderInfo, _ = syscall.GetProcAddress(a.dll, "mpv_render_context_get_info")
	if v := mpvCall(a.version); v>>16 != 2 || v&0xffff < 6 {
		syscall.FreeLibrary(a.dll)
		return nil, fmt.Errorf("libmpv: Client API %d.%d (2.6 以上の 2.x が必要)", v>>16, v&0xffff)
	}
	return a, nil
}

//go:uintptrescapes
func mpvCall(proc uintptr, args ...uintptr) uintptr {
	result, _, _ := syscall.SyscallN(proc, args...)
	return result
}

func mpvCheck(operation string, status int32) error {
	if status >= 0 {
		return nil
	}
	return fmt.Errorf("libmpv: %s (%d)", operation, status)
}

func mpvString(p *byte) string {
	if p == nil {
		return ""
	}
	buf := unsafe.Pointer(p)
	for n := 0; n < 4096; n++ {
		if *(*byte)(unsafe.Add(buf, n)) == 0 {
			return string(unsafe.Slice(p, n))
		}
	}
	return ""
}
