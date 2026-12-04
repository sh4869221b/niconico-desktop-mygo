//go:build windows && amd64 && !mygo_nowebview && (mygo_auth_sta_canary || mygo_auth_sta_diagnostic)

package windows

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"github.com/egoist/mygo/internal/platform"
)

// Each owner creates and closes its own environment, HWND and controller.
func runAuthSTA(ctx context.Context, dir, profile string, jobs <-chan func(uintptr), ready chan<- error, observeBrowser func(uint32) error) {
	if err := ctx.Err(); err != nil {
		ready <- err
		return
	}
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
	if err := ctx.Err(); err != nil {
		ready <- err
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
		return owner.createController(&dataStore{profile: profile}, hwnd, false, h)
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
	if err := ctx.Err(); err != nil {
		ready <- err
		return
	}
	hr = comCall(controller, ctlGetCoreWebView2, uintptr(unsafe.Pointer(&view)))
	if failed(hr) || view == 0 {
		ready <- hresultError("opening probe view", hr)
		return
	}
	defer release(view)
	if observeBrowser != nil {
		var pid uint32
		hr = comCall(view, wvGetBrowserProcessId, uintptr(unsafe.Pointer(&pid)))
		if failed(hr) || pid == 0 {
			ready <- hresultError("identifying probe browser process", hr)
			return
		}
		if err := observeBrowser(pid); err != nil {
			ready <- err
			return
		}
	}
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

// DiagnosticCookieReader snapshots configuration on the application STA.
// The returned function is called by the existing account request worker.
func (a appController) DiagnosticCookieReader(store platform.DataStore) (func(context.Context, string, string) ([]platform.Cookie, error), error) {
	b, s := a.b, storeOf(store)
	if s == nil || s.private || s.closed || s.b != b || b.env == 0 || b.exiting ||
		b.envUnthrottled || b.envAutoplay || len(b.languages) != 0 {
		return nil, errors.New("unsupported WebView2 authentication environment")
	}
	for _, name := range []string{"WEBVIEW2_USER_DATA_FOLDER", "WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS", "WEBVIEW2_PIPE_FOR_SCRIPT_DEBUGGER"} {
		if _, ok := os.LookupEnv(name); ok {
			return nil, errors.New("WebView2 configuration override is active")
		}
	}
	dir := os.Getenv("LOCALAPPDATA")
	if dir == "" {
		dir = os.TempDir()
	}
	dir = filepath.Join(dir, sanitize(b.name), "WebView2")
	profile := s.profile
	return func(ctx context.Context, url, name string) ([]platform.Cookie, error) {
		return readAuthSTA(ctx, dir, profile, url, name)
	}, nil
}

func readAuthSTA(ctx context.Context, dir, profile, url, name string) ([]platform.Cookie, error) {
	return readAuthSTAWithObserver(ctx, dir, profile, url, name, nil)
}

func readAuthSTAWithObserver(ctx context.Context, dir, profile, url, name string, observeBrowser func(uint32) error) ([]platform.Cookie, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// One bounded transaction. Do not leave a second browser controller idle.
	jobs := make(chan func(uintptr), 1)
	ready := make(chan error, 1)
	done := make(chan struct{})
	var values []platform.Cookie
	var readErr error
	jobs <- func(manager uintptr) {
		if ctx.Err() != nil {
			return
		}
		complete := false
		hr := withHandler(func(hr, list uintptr) {
			defer func() { complete = true }()
			if ctx.Err() != nil {
				return
			}
			if failed(hr) || list == 0 {
				readErr = hresultError("reading authentication state", hr)
				return
			}
			readErr = cookieEach(list, func(cookie uintptr) error {
				found, err := cookieString(cookie, cookieGetName)
				if err != nil || found != name {
					return err
				}
				value, err := readWindowsCookie(cookie)
				if err == nil {
					values = append(values, value)
				}
				return err
			})
		}, func(handler uintptr) uintptr {
			return comCall(manager, cookieManagerGet, uintptr(unsafe.Pointer(u16(url))), handler)
		})
		if failed(hr) {
			readErr = hresultError("starting authentication state read", hr)
			return
		}
		if err := pumpAuthProbeUntil(func() bool { return complete }); err != nil {
			readErr = err
		}
	}
	close(jobs)
	go func() { defer close(done); runAuthSTA(ctx, dir, profile, jobs, ready, observeBrowser) }()
	// Wait on the request goroutine so teardown completes before another tick
	// may start. The main STA continues pumping throughout.
	<-done
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := <-ready; err != nil {
		return nil, err
	}
	return values, readErr
}
