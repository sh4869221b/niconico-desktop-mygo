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

	"github.com/egoist/mygo/internal/authsta"
	"github.com/egoist/mygo/internal/platform"
)

// The cold probe and existing synthetic control use a short-lived owner.
func runAuthSTA(ctx context.Context, config webViewEnvironmentConfig, profile string, jobs <-chan func(uintptr), ready chan<- error, observeBrowser func(uint32) error) {
	serveAuthSTA(ctx, config, profile, func(err error) { ready <- err }, observeBrowser, func(manager uintptr) {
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
	})
}

// All COM objects and the host HWND belong to this OS thread.
func serveAuthSTA(ctx context.Context, config webViewEnvironmentConfig, profile string, ready func(error), observeBrowser func(uint32) error, serve func(uintptr)) {
	if err := ctx.Err(); err != nil {
		ready(authsta.FromError(authsta.Transaction, err))
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded)
	if failed(hr) {
		ready(authsta.FromError(authsta.Apartment, hresultError("initializing probe STA", hr)))
		return
	}
	defer procCoUninitialize.Call()
	hwnd := createWindow(0, "STATIC", "", wsOverlapped, 0, 0, 32, 32, 0)
	if hwnd == 0 {
		ready(authsta.Reject(authsta.HostWindow))
		return
	}
	defer procDestroyWindow.Call(hwnd)

	if err := ctx.Err(); err != nil {
		ready(authsta.FromError(authsta.EnvironmentStart, err))
		return
	}
	var env, controller, view uintptr
	var completed bool
	pendingEnv := true
	var result error
	// Use the same accepted options exactly once. A second attempt with
	// different options would no longer be comparable to the main environment.
	err := createEnvironmentWith(loaderProc(), config.userData, config.language, config.arguments, func(p uintptr, err error) {
		if !pendingEnv || completed {
			release(p)
			return
		}
		env, result, completed = p, err, true
	})
	if err != nil {
		pendingEnv = false
		ready(authsta.FromError(authsta.EnvironmentStart, err))
		return
	}
	err = pumpAuthProbeUntil(func() bool { return completed })
	pendingEnv = false
	if err != nil {
		ready(authsta.Timeout(authsta.EnvironmentWait))
		return
	}
	if env != 0 {
		defer release(env)
	}
	if result != nil {
		ready(authsta.FromError(authsta.EnvironmentCallback, result))
		return
	}
	if err := ctx.Err(); err != nil {
		ready(authsta.FromError(authsta.EnvironmentCallback, err))
		return
	}
	// Validate the effective directory before creating a controller. A policy
	// can redirect the environment even when no environment override is set.
	env10 := queryInterface(env, &iidICoreWebView2Environment10)
	if env10 == 0 {
		ready(authsta.Reject(authsta.ProfileInterface))
		return
	}
	const env7GetUserDataFolder = 15
	effective, err := cookieString(env10, env7GetUserDataFolder)
	release(env10)
	if err != nil {
		ready(authsta.FromError(authsta.DirectoryRead, err))
		return
	}
	if !strings.EqualFold(filepath.Clean(effective), filepath.Clean(config.userData)) {
		ready(authsta.Reject(authsta.DirectoryMatch))
		return
	}
	if err := ctx.Err(); err != nil {
		ready(authsta.FromError(authsta.ControllerStart, err))
		return
	}
	// Only the environment field is used by createController.
	owner := Backend{env: env}
	completed = false
	pendingController := true
	hr = withHandler(func(hr, p uintptr) {
		if !pendingController || completed {
			return
		}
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
		pendingController = false
		ready(authsta.FromError(authsta.ControllerStart, hresultError("starting probe controller", hr)))
		return
	}
	err = pumpAuthProbeUntil(func() bool { return completed })
	pendingController = false
	if controller != 0 {
		defer release(controller)
		defer comCall(controller, ctlClose)
	}
	if err != nil {
		ready(authsta.Timeout(authsta.ControllerWait))
		return
	}
	if result != nil {
		ready(authsta.FromError(authsta.ControllerCallback, result))
		return
	}
	if err := ctx.Err(); err != nil {
		ready(authsta.FromError(authsta.View, err))
		return
	}
	hr = comCall(controller, ctlGetCoreWebView2, uintptr(unsafe.Pointer(&view)))
	if failed(hr) || view == 0 {
		ready(authsta.FromError(authsta.View, hresultError("opening probe view", hr)))
		return
	}
	defer release(view)
	if observeBrowser != nil {
		var pid uint32
		hr = comCall(view, wvGetBrowserProcessId, uintptr(unsafe.Pointer(&pid)))
		if failed(hr) || pid == 0 {
			ready(authsta.FromError(authsta.BrowserObservation, hresultError("identifying probe browser process", hr)))
			return
		}
		if err := observeBrowser(pid); err != nil {
			ready(authsta.FromError(authsta.BrowserObservation, err))
			return
		}
	}
	manager, err := cookieManagerOf(view)
	if err != nil {
		ready(authsta.FromError(authsta.Manager, err))
		return
	}
	defer release(manager)
	ready(nil)
	serve(manager)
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
func (a appController) DiagnosticCookieReader(store platform.DataStore, timing *authsta.Timing) (func(context.Context, string, string) ([]platform.Cookie, error), error) {
	config, profile, err := a.diagnosticAuthConfig(store)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, url, name string) ([]platform.Cookie, error) {
		return readAuthSTAWithObserver(ctx, config, profile, url, name, nil, timing)
	}, nil
}

func (a appController) diagnosticAuthConfig(store platform.DataStore) (webViewEnvironmentConfig, string, error) {
	b, s := a.b, storeOf(store)
	if s == nil || s.private || s.closed || s.b != b || s.profile == "" {
		return webViewEnvironmentConfig{}, "", authsta.Reject(authsta.Store)
	}
	if b.env == 0 || b.exiting {
		return webViewEnvironmentConfig{}, "", authsta.Reject(authsta.Owner)
	}
	for _, name := range []string{"WEBVIEW2_USER_DATA_FOLDER", "WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS", "WEBVIEW2_PIPE_FOR_SCRIPT_DEBUGGER"} {
		if _, ok := os.LookupEnv(name); ok {
			return webViewEnvironmentConfig{}, "", authsta.Reject(authsta.Override)
		}
	}
	config := b.envConfig
	if config.userData == "" {
		return webViewEnvironmentConfig{}, "", authsta.Reject(authsta.Config)
	}
	return config, s.profile, nil
}

func readAuthSTA(ctx context.Context, config webViewEnvironmentConfig, profile, url, name string) ([]platform.Cookie, error) {
	return readAuthSTAWithObserver(ctx, config, profile, url, name, nil, nil)
}

func readAuthSTAWithObserver(ctx context.Context, config webViewEnvironmentConfig, profile, url, name string, observeBrowser func(uint32) error, timing *authsta.Timing) ([]platform.Cookie, error) {
	if err := ctx.Err(); err != nil {
		return nil, authsta.FromError(authsta.Transaction, err)
	}
	// One bounded transaction. Do not leave a second browser controller idle.
	jobs := make(chan func(uintptr), 1)
	ready := make(chan error, 1)
	done := make(chan struct{})
	var values []platform.Cookie
	var readErr error
	finishSetup := timing.Begin(authsta.Setup)
	var finishTeardown func()
	jobs <- func(manager uintptr) {
		finishSetup()
		finishRead := timing.Begin(authsta.CookieRead)
		defer func() {
			finishRead()
			finishTeardown = timing.Begin(authsta.Teardown)
		}()
		values, readErr = readAuthSTACookies(ctx, manager, url, name)
	}
	close(jobs)
	go func() {
		defer close(done)
		runAuthSTA(ctx, config, profile, jobs, ready, observeBrowser)
		if finishTeardown == nil {
			// Startup failed before the cookie job ran. This also includes cleanup
			// of any resources that were created before the failure.
			finishSetup()
		} else {
			finishTeardown()
		}
	}()
	// Wait on the request goroutine so teardown completes before another tick
	// may start. The main STA continues pumping throughout.
	<-done
	if err := <-ready; err != nil {
		return nil, err
	}
	if readErr != nil {
		return nil, readErr
	}
	if err := ctx.Err(); err != nil {
		return nil, authsta.FromError(authsta.Transaction, err)
	}
	return values, nil
}

// readAuthSTACookies runs on the owner thread, including value decoding.
func readAuthSTACookies(ctx context.Context, manager uintptr, url, name string) ([]platform.Cookie, error) {
	return awaitAuthSTACookies(ctx, func(fn func(uintptr, uintptr)) uintptr {
		return withHandler(fn, func(handler uintptr) uintptr {
			return comCall(manager, cookieManagerGet, uintptr(unsafe.Pointer(u16(url))), handler)
		})
	}, pumpAuthProbeUntil, func(list uintptr) ([]platform.Cookie, error) {
		var values []platform.Cookie
		err := cookieEach(list, func(cookie uintptr) error {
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
		return values, err
	})
}

func awaitAuthSTACookies(ctx context.Context, issue func(func(uintptr, uintptr)) uintptr, pump func(func() bool) error, decode func(uintptr) ([]platform.Cookie, error)) ([]platform.Cookie, error) {
	if err := ctx.Err(); err != nil {
		return nil, authsta.FromError(authsta.CookieStart, err)
	}

	pending, complete := true, false
	defer func() { pending = false }()
	var values []platform.Cookie
	var result error
	hr := issue(func(hr, list uintptr) {
		if !pending || complete {
			return
		}
		complete = true
		if err := ctx.Err(); err != nil {
			result = authsta.FromError(authsta.CookieCallback, err)
			return
		}
		if failed(hr) || list == 0 {
			result = authsta.FromError(authsta.CookieCallback, hresultError("reading authentication state", hr))
			return
		}
		decoded, err := decode(list)
		if err != nil {
			result = authsta.FromError(authsta.CookieProperties, err)
			return
		}
		values = decoded
	})
	if failed(hr) {
		return nil, authsta.FromError(authsta.CookieStart, hresultError("starting authentication state read", hr))
	}
	if err := pump(func() bool { return complete }); err != nil {
		return nil, authsta.Timeout(authsta.CookieWait)
	}
	if result != nil {
		return nil, result
	}
	if err := ctx.Err(); err != nil {
		return nil, authsta.FromError(authsta.Transaction, err)
	}
	return values, nil
}
