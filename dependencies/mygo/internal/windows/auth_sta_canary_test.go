//go:build windows && amd64 && !mygo_nowebview && mygo_auth_sta_canary

package windows

import (
	"context"
	"errors"
	"os"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/egoist/mygo/internal/authsta"
)

const staProbeDomain = "auth-sta.example.invalid"
const staProbeCookie = "mygo_sta_probe"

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
	dir, err := os.MkdirTemp("", "mygo-auth-sta-")
	if err != nil {
		t.Fatal("creating disposable WebView2 directory")
	}

	config := webViewEnvironmentConfig{userData: dir, language: "en-US"}

	var processMu sync.Mutex
	var processes []syscall.Handle
	trackingClosed := false
	trackingUncertain := false
	watchBrowser := func(pid uint32) error {
		handle, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, pid)
		if err != nil {
			return err
		}
		processMu.Lock()
		if trackingClosed {
			_ = syscall.CloseHandle(handle)
		} else {
			processes = append(processes, handle)
		}
		processMu.Unlock()
		return nil
	}
	var owners []func() bool
	t.Cleanup(func() {
		stopped := true
		for i := len(owners) - 1; i >= 0; i-- {
			if !owners[i]() {
				stopped = false
			}
		}
		processMu.Lock()
		trackingClosed = true
		handles := processes
		processMu.Unlock()
		defer func() {
			for _, handle := range handles {
				_ = syscall.CloseHandle(handle)
			}
		}()
		if !stopped {
			t.Error("STA shutdown timed out; temporary profile retained")
			return
		}
		if trackingUncertain || len(handles) == 0 {
			t.Error("browser retirement could not be verified; temporary profile retained")
			return
		}
		if err := waitAuthProbeBrowsers(handles, 12*time.Second); err != nil {
			t.Errorf("temporary profile retained: %v", err)
			return
		}
		if err := removeAuthProbeDir(dir, 4*time.Second); err != nil {
			t.Error("temporary profile deletion did not complete")
		}
	})
	type probeOwner struct {
		jobs chan func(uintptr)
		stop func() bool
	}
	start := func() probeOwner {
		jobs := make(chan func(uintptr))
		ready := make(chan error, 1)
		done := make(chan struct{})
		go func() {
			defer close(done)
			runAuthSTA(context.Background(), config, "MyGoSTAProbe", jobs, ready, watchBrowser)
		}()
		stop := sync.OnceValue(func() bool {
			close(jobs)
			select {
			case <-done:
				return true
			case <-time.After(20 * time.Second):
				return false
			}
		})
		owners = append(owners, stop)
		select {
		case err := <-ready:
			if err != nil {
				trackingUncertain = true
				t.Fatal(err)
			}
		case <-time.After(20 * time.Second):
			trackingUncertain = true
			t.Fatal("STA startup timed out")
		}
		return probeOwner{jobs, stop}
	}
	run := func(t *testing.T, jobs chan func(uintptr), fn func(uintptr) error) {
		t.Helper()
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
	// Exercise the application transaction helper while both existing
	// controllers keep the named profile open.
	run(t, official.jobs, func(manager uintptr) error { return setAuthProbeCookie(manager, true) })
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	deadline := time.Now().Add(2 * time.Second)
	for {
		var tick int64
		timing := authsta.NewTiming(func() int64 { tick++; return tick })
		values, err := readAuthSTAWithObserver(ctx, config, "MyGoSTAProbe", "https://"+staProbeDomain+"/", staProbeCookie, watchBrowser, timing)
		if err != nil {
			trackingUncertain = true
			t.Fatal(err)
		}
		if len(values) == 1 && values[0].Name == staProbeCookie {
			want := []int{authsta.Setup, authsta.CookieRead, authsta.Teardown}
			var previous int64
			timing.Intervals(func(phase int, start, end int64) {
				if len(want) == 0 || phase != want[0] || start <= previous || end <= start {
					t.Fatalf("unexpected native interval: phase=%d start=%d end=%d", phase, start, end)
				}
				want = want[1:]
				previous = end
			})
			if len(want) != 0 {
				t.Fatalf("missing native intervals: %v", want)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("app transaction did not see synthetic marker")
		}
		time.Sleep(10 * time.Millisecond)
	}
	canceled, stop := context.WithCancel(context.Background())
	stop()
	if _, err := readAuthSTA(canceled, config, "MyGoSTAProbe", "https://"+staProbeDomain+"/", staProbeCookie); !errors.Is(err, context.Canceled) {
		t.Fatal("app transaction accepted an already canceled request")
	}

	for _, want := range []bool{false, true, false} {
		run(t, official.jobs, func(manager uintptr) error { return setAuthProbeCookie(manager, want) })
		run(t, auth.jobs, func(manager uintptr) error {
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
	run(t, auth.jobs, func(manager uintptr) error {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		if _, err := readAuthProbeCookie(ctx, manager, cancel); !errors.Is(err, context.Canceled) {
			return errors.New("canceled probe read published a result")
		}
		return nil
	})
	t.Run("retained", func(t *testing.T) {
		var setups int
		warm, err := startRetainedAuthSTA(config, "MyGoSTAProbe", func(pid uint32) error {
			setups++
			return watchBrowser(pid)
		})
		if err != nil {
			t.Fatal(err)
		}
		stopWarm := sync.OnceValue(func() bool {
			warm.Stop()
			select {
			case <-warm.Done:
				return true
			case <-time.After(20 * time.Second):
				return false
			}
		})
		owners = append(owners, stopWarm)
		ready := make(chan error, 1)
		go func() { ready <- warm.Ready() }()
		select {
		case err := <-ready:
			if err != nil {
				trackingUncertain = true
				t.Fatal(err)
			}
		case <-time.After(20 * time.Second):
			trackingUncertain = true
			t.Fatal("retained STA startup timed out")
		}
		for _, want := range []bool{false, true, false} {
			run(t, official.jobs, func(manager uintptr) error { return setAuthProbeCookie(manager, want) })
			deadline := time.Now().Add(time.Second)
			for {
				var tick int64
				timing := authsta.NewTiming(func() int64 { tick++; return tick })
				readCtx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				rows, err := warm.Read(readCtx, "https://"+staProbeDomain+"/", staProbeCookie, timing)
				cancel()
				if err != nil {
					t.Fatal(err)
				}
				phases := 0
				timing.Intervals(func(phase int, start, end int64) {
					phases++
					if phase != authsta.CookieRead || end <= start {
						t.Fatalf("unexpected retained phase %d", phase)
					}
				})
				if phases != 1 {
					t.Fatalf("retained read emitted %d phases", phases)
				}
				if (len(rows) == 1) == want {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("retained controller did not see the synthetic marker change")
				}
				time.Sleep(10 * time.Millisecond)
			}
		}
		if setups != 1 {
			t.Fatalf("retained reads created %d controllers", setups)
		}
		canceled, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := warm.Read(canceled, "", "", nil); !errors.Is(err, context.Canceled) {
			t.Fatalf("retained read accepted cancellation: %v", err)
		}
		if !stopWarm() {
			t.Fatal("retained owner did not stop")
		}
		if _, err := warm.Read(t.Context(), "", "", nil); err == nil {
			t.Fatal("retired controller accepted a new read")
		}
	})
	if !official.stop() {
		t.Fatal("first owner did not stop")
	}
	run(t, auth.jobs, func(manager uintptr) error {
		present, err := readAuthProbeCookie(context.Background(), manager, nil)
		if err != nil {
			return err
		}
		if present {
			return errors.New("marker reappeared after first owner stopped")
		}
		return nil
	})

}

func waitAuthProbeBrowsers(processes []syscall.Handle, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for _, handle := range processes {
		remaining := max(0, time.Until(deadline))
		event, err := syscall.WaitForSingleObject(handle, uint32(remaining/time.Millisecond))
		if err != nil {
			return err
		}
		if event != syscall.WAIT_OBJECT_0 {
			return errors.New("test browser retirement timed out")
		}
	}
	return nil
}

func removeAuthProbeDir(dir string, timeout time.Duration) error {
	const errorSharingViolation = syscall.Errno(32)
	deadline := time.Now().Add(timeout)
	for {
		err := os.RemoveAll(dir)
		if err == nil {
			return nil
		}
		// Helper processes can still release directory handles after the browser
		// process has signaled. Retry only removal failures that can clear.
		if (!errors.Is(err, syscall.ERROR_DIR_NOT_EMPTY) && !errors.Is(err, errorSharingViolation)) || time.Now().After(deadline) {
			return err
		}
		time.Sleep(50 * time.Millisecond)
	}
}
