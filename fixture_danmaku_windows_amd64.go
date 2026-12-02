//go:build mygo_experiment_mpv && mygo_compare_danmaku

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"

	"github.com/egoist/mygo"
)

const fixtureDanmakuDiagnostic = true
const fixtureDanmakuFlag = "--diagnostic-danmaku-on"

type fixtureDanmakuSample struct {
	MyGoReduceMotion bool   `json:"mygo_reduce_motion"`
	DanmakuShown     bool   `json:"danmaku_shown"`
	DanmakuPolicy    string `json:"danmaku_policy"`
}

type fixtureDanmakuReceipt struct {
	Schema                    string                `json:"schema"`
	Backend                   string                `json:"backend"`
	WindowsAnimationsAtStart  *bool                 `json:"windows_animations_at_start"`
	WindowsAnimationsAtFinish *bool                 `json:"windows_animations_at_finish"`
	FixtureOverrideApplied    bool                  `json:"fixture_override_applied"`
	First                     *fixtureDanmakuSample `json:"first"`
	Last                      *fixtureDanmakuSample `json:"last"`
	DisplayStateChanged       bool                  `json:"display_state_changed"`
}

func (r *fixtureDanmakuReceipt) apply(b *browser) {
	// Same policy as choosing "表示", scoped to this unsaved fixture profile.
	b.nativeDisplay.Danmaku = "show"
	b.observeFixtureDanmaku = r.observe
	r.FixtureOverrideApplied = true
}

func (r *fixtureDanmakuReceipt) observe(reduceMotion, shown bool, policy string) {
	sample := fixtureDanmakuSample{MyGoReduceMotion: reduceMotion, DanmakuShown: shown, DanmakuPolicy: policy}
	if r.First == nil {
		r.First, r.Last = new(fixtureDanmakuSample), new(fixtureDanmakuSample)
		*r.First = sample
	}
	if *r.First != sample {
		r.DisplayStateChanged = true
	}
	*r.Last = sample
}

func prepareFixtureDanmaku(args []string) (func(*browser), error) {
	if len(args) == 0 {
		return nil, nil
	}
	if len(args) != 2 || args[0] != fixtureDanmakuFlag || !filepath.IsAbs(args[1]) {
		return nil, errors.New("usage: --libmpv-fixture <synthetic HLS directory> [--diagnostic-danmaku-on <new absolute JSON path>]")
	}
	file, err := os.OpenFile(args[1], os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, errors.New("could not create the new danmaku receipt")
	}
	backend := "mf"
	if useNativeMPV() {
		backend = "libmpv-d3d11"
	}
	r := fixtureDanmakuReceipt{Schema: "mygo-fixture-danmaku-v1", Backend: backend,
		WindowsAnimationsAtStart: windowsClientAreaAnimations()}
	mygo.App.OnQuit(func() {
		r.WindowsAnimationsAtFinish = windowsClientAreaAnimations()
		err := json.NewEncoder(file).Encode(r)
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "could not write the danmaku receipt")
		}
	})
	return r.apply, nil
}

func windowsClientAreaAnimations() *bool {
	const loadLibrarySearchSystem32 = 0x800
	const spiGetClientAreaAnimation = 0x1042
	load := syscall.NewLazyDLL("kernel32.dll").NewProc("LoadLibraryExW")
	name, _ := syscall.UTF16PtrFromString("user32.dll")
	module, _, _ := load.Call(uintptr(unsafe.Pointer(name)), 0, loadLibrarySearchSystem32)
	if module == 0 {
		return nil
	}
	defer syscall.FreeLibrary(syscall.Handle(module))
	get, err := syscall.GetProcAddress(syscall.Handle(module), "SystemParametersInfoW")
	if err != nil {
		return nil
	}
	var enabled int32
	ok, _, _ := syscall.SyscallN(get, spiGetClientAreaAnimation, 0, uintptr(unsafe.Pointer(&enabled)), 0)
	if ok == 0 {
		return nil
	}
	value := enabled != 0
	return &value
}
