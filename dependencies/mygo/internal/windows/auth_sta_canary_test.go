//go:build windows && amd64 && !mygo_nowebview && mygo_auth_sta_canary

package windows

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"
)

const staProbeDomain = "auth-sta.example.invalid"
const staProbeCookie = "mygo_sta_probe"

// Each owner creates and closes its own environment, HWND and controller.
func runAuthProbeSTA(dir string, jobs <-chan func(uintptr), ready chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded)
	if failed(hr) {
		ready <- hresultError("initializing probe STA", hr)
		return
	}
	defer procCoUninitialize.Call()
	hwnd := createWindow(0, "STATIC", "", wsOverlapped, 0, 0, 32, 32, 0)
	if hwnd == 0 {
		ready <- errors.New("creating probe HWND")
		return
	}
	defer procDestroyWindow.Call(hwnd)

	var env, controller, view uintptr
	var completed bool
	var result error
	err := createEnvironment(dir, "", browserArguments(false, false), func(p uintptr, _ bool, err error) {
		env, result, completed = p, err, true
	})
	if err == nil {
		err = pumpAuthProbeUntil(func() bool { return completed })
	}
	if env != 0 {
		defer release(env)
	}
	if err == nil {
		err = result
	}
	if err != nil {
		ready <- err
		return
	}
	// Validate the effective directory before creating a controller. A policy
	// can redirect the environment even when no environment override is set.
	env10 := queryInterface(env, &iidICoreWebView2Environment10)
	if env10 == 0 {
		ready <- errNoProfiles
		return
	}
	const env7GetUserDataFolder = 15
	effective, err := cookieString(env10, env7GetUserDataFolder)
	release(env10)
	if err != nil || !strings.EqualFold(filepath.Clean(effective), filepath.Clean(dir)) {
		ready <- errors.New("WebView2 probe directory could not be verified")
		return
	}
	// Only the environment field is used by createController.
	owner := Backend{env: env}
	completed = false
	hr = withHandler(func(hr, p uintptr) {
		if failed(hr) || p == 0 {
			result = hresultError("creating probe controller", hr)
		} else {
			addRef(p)
			controller = p
		}
		completed = true
	}, func(h uintptr) uintptr {
		return owner.createController(&dataStore{profile: "MyGoSTAProbe"}, hwnd, false, h)
	})
	if failed(hr) {
		ready <- hresultError("starting probe controller", hr)
		return
	}
	err = pumpAuthProbeUntil(func() bool { return completed })
	if controller != 0 {
		defer release(controller)
		defer comCall(controller, ctlClose)
	}
	if err == nil {
		err = result
	}
	if err != nil {
		ready <- err
		return
	}
	hr = comCall(controller, ctlGetCoreWebView2, uintptr(unsafe.Pointer(&view)))
	if failed(hr) || view == 0 {
		ready <- hresultError("opening probe view", hr)
		return
	}
	defer release(view)
	manager, err := cookieManagerOf(view)
	if err != nil {
		ready <- err
		return
	}
	defer release(manager)
	ready <- nil
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case job, open := <-jobs:
			if !open {
				return
			}
			job(manager)
		case <-ticker.C:
			pumpAuthProbeMessages()
		}
	}
}

func pumpAuthProbeMessages() {
	var m msg
	for range 64 {
		r, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, pmRemove)
		if r == 0 {
			return
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func pumpAuthProbeUntil(ready func() bool) error {
	deadline := time.Now().Add(8 * time.Second)
	for !ready() && time.Now().Before(deadline) {
		pumpAuthProbeMessages()
		if !ready() {
			time.Sleep(5 * time.Millisecond)
		}
	}
	if !ready() {
		return errors.New("WebView2 probe completion timed out")
	}
	return nil
}

func setAuthProbeCookie(manager uintptr, present bool) error {
	if !present {
		hr := comCall(manager, cookieManagerDeleteWithDomainAndPath, uintptr(unsafe.Pointer(u16(staProbeCookie))), uintptr(unsafe.Pointer(u16(staProbeDomain))), uintptr(unsafe.Pointer(u16("/"))))
		if failed(hr) {
			return hresultError("deleting synthetic probe marker", hr)
		}
		return nil
	}
	var cookie uintptr
	hr := comCall(manager, cookieManagerCreate, uintptr(unsafe.Pointer(u16(staProbeCookie))), uintptr(unsafe.Pointer(u16("synthetic"))), uintptr(unsafe.Pointer(u16(staProbeDomain))), uintptr(unsafe.Pointer(u16("/"))), uintptr(unsafe.Pointer(&cookie)))
	if failed(hr) || cookie == 0 {
		return hresultError("creating synthetic probe marker", hr)
	}
	defer release(cookie)
	if hr := comCall(manager, cookieManagerAdd, cookie); failed(hr) {
		return hresultError("setting synthetic probe marker", hr)
	}
	return nil
}

func readAuthProbeCookie(ctx context.Context, manager uintptr, afterIssue func()) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	var completed, present bool
	var result error
	hr := withHandler(func(hr, list uintptr) {
		defer func() { completed = true }()
		if ctx.Err() != nil {
			return
		}
		if failed(hr) || list == 0 {
			result = hresultError("reading synthetic probe marker", hr)
			return
		}
		result = cookieEach(list, func(c uintptr) error {
			name, err := cookieString(c, cookieGetName)
			present = present || name == staProbeCookie
			return err
		})
	}, func(handler uintptr) uintptr {
		return comCall(manager, cookieManagerGet, uintptr(unsafe.Pointer(u16("https://"+staProbeDomain+"/"))), handler)
	})
	if failed(hr) {
		return false, hresultError("starting synthetic probe read", hr)
	}
	if afterIssue != nil {
		afterIssue()
	}
	if err := pumpAuthProbeUntil(func() bool { return completed }); err != nil {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	return present, result
}

func TestAuthSTASyntheticSharedProfile(t *testing.T) {
	// The official loader can honor a user-data override. Never permit it here.
	for _, name := range []string{"WEBVIEW2_USER_DATA_FOLDER", "WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS", "WEBVIEW2_PIPE_FOR_SCRIPT_DEBUGGER"} {
		if _, ok := os.LookupEnv(name); ok {
			t.Skip("WebView2 configuration override is set")
		}
	}
	dir := t.TempDir()
	start := func() chan func(uintptr) {
		jobs := make(chan func(uintptr))
		ready := make(chan error, 1)
		done := make(chan struct{})
		go func() { defer close(done); runAuthProbeSTA(dir, jobs, ready) }()
		t.Cleanup(func() {
			close(jobs)
			select {
			case <-done:
			case <-time.After(20 * time.Second):
				t.Error("STA shutdown timed out")
			}
		})
		select {
		case err := <-ready:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(20 * time.Second):
			t.Fatal("STA startup timed out")
		}
		return jobs
	}
	run := func(jobs chan func(uintptr), fn func(uintptr) error) {
		result := make(chan error, 1)
		select {
		case jobs <- func(manager uintptr) { result <- fn(manager) }:
		case <-time.After(10 * time.Second):
			t.Fatal("STA dispatch timed out")
		}
		select {
		case err := <-result:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("STA request timed out")
		}
	}
	official, auth := start(), start()
	for _, want := range []bool{false, true, false} {
		run(official, func(manager uintptr) error { return setAuthProbeCookie(manager, want) })
		run(auth, func(manager uintptr) error {
			deadline := time.Now().Add(time.Second)
			for {
				got, err := readAuthProbeCookie(context.Background(), manager, nil)
				if err != nil || got == want {
					return err
				}
				if time.Now().After(deadline) {
					return errors.New("synthetic marker did not synchronize")
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
	run(auth, func(manager uintptr) error {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		if _, err := readAuthProbeCookie(ctx, manager, cancel); !errors.Is(err, context.Canceled) {
			return errors.New("canceled probe read published a result")
		}
		return nil
	})
}
