//go:build windows && amd64 && !mygo_nowebview && mygo_auth_sta_canary

package windows

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
	"unsafe"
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
	dir := t.TempDir()
	start := func() chan func(uintptr) {
		jobs := make(chan func(uintptr))
		ready := make(chan error, 1)
		done := make(chan struct{})
		go func() { defer close(done); runAuthSTA(context.Background(), dir, "MyGoSTAProbe", jobs, ready) }()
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
	// Exercise the application transaction helper while both existing
	// controllers keep the named profile open.
	run(official, func(manager uintptr) error { return setAuthProbeCookie(manager, true) })
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	deadline := time.Now().Add(2 * time.Second)
	for {
		values, err := readAuthSTA(ctx, dir, "MyGoSTAProbe", "https://"+staProbeDomain+"/", staProbeCookie)
		if err != nil {
			t.Fatal(err)
		}
		if len(values) == 1 && values[0].Name == staProbeCookie {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("app transaction did not see synthetic marker")
		}
		time.Sleep(10 * time.Millisecond)
	}
	canceled, stop := context.WithCancel(context.Background())
	stop()
	if _, err := readAuthSTA(canceled, dir, "MyGoSTAProbe", "https://"+staProbeDomain+"/", staProbeCookie); !errors.Is(err, context.Canceled) {
		t.Fatal("app transaction accepted an already canceled request")
	}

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
