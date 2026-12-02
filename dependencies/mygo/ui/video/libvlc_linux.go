//go:build mygo_libvlc && (amd64 || arm64)

package video

import (
	"errors"
	"path/filepath"

	"github.com/ebitengine/purego"
)

// Linux is used to exercise the shared VLC adapter on the Cloud runner.
func loadVLC(directory string, d *vlcStartup) (func(string) (uintptr, error), func(), error) {
	if !filepath.IsAbs(directory) {
		return nil, nil, errors.New("LibVLC: specify an absolute library directory")
	}
	d.step("dll-load")
	dll, err := purego.Dlopen(filepath.Join(directory, "libvlc.so.5"), purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil, nil, err
	}
	return func(name string) (uintptr, error) {
		return purego.Dlsym(dll, name)
	}, func() { _ = purego.Dlclose(dll) }, nil
}
