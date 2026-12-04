//go:build windows && amd64 && !mygo_nowebview && (mygo_auth_sta_canary || mygo_auth_sta_diagnostic)

package windows

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"github.com/egoist/mygo/internal/authsta"
	"github.com/egoist/mygo/internal/platform"
)

type retainedAuthSTA struct {
	ctx    context.Context
	cancel context.CancelFunc
	jobs   chan func(uintptr)
	ready  chan struct{}
	done   chan struct{}
	result error // published by closing ready
	busy   atomic.Bool

	mu   sync.Mutex
	wake uintptr // guarded against signaling a retired handle
}

func (a appController) NewDiagnosticRetainedAuth(store platform.DataStore) (*platform.DiagnosticRetainedAuth, error) {
	config, profile, err := a.diagnosticAuthConfig(store)
	if err != nil {
		return nil, err
	}
	return startRetainedAuthSTA(config, profile, nil)
}

func startRetainedAuthSTA(config webViewEnvironmentConfig, profile string, observeBrowser func(uint32) error) (*platform.DiagnosticRetainedAuth, error) {
	wake, _, _ := procCreateEventW.Call(0, 0, 0, 0) // auto-reset
	if wake == 0 {
		return nil, authsta.Reject(authsta.RetainedOwner)
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := &retainedAuthSTA{
		ctx: ctx, cancel: cancel, wake: wake,
		jobs: make(chan func(uintptr), 1), ready: make(chan struct{}), done: make(chan struct{}),
	}
	go func() {
		defer close(r.done)
		defer r.cancel()
		defer func() {
			r.mu.Lock()
			procCloseHandle.Call(r.wake)
			r.wake = 0
			r.mu.Unlock()
		}()
		serveAuthSTA(ctx, config, profile, func(err error) {
			r.result = err
			close(r.ready)
		}, observeBrowser, func(manager uintptr) {
			r.pump(manager, wake)
		})
	}()
	return &platform.DiagnosticRetainedAuth{
		Ready: r.waitReady, Read: r.read, Stop: r.stop, Done: r.done,
	}, nil
}

func (r *retainedAuthSTA) waitReady() error {
	<-r.ready
	if r.result != nil {
		return r.result
	}
	if r.ctx.Err() != nil {
		return authsta.Reject(authsta.RetainedOwner)
	}
	return nil
}

func (r *retainedAuthSTA) stop() {
	r.cancel()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.wake != 0 {
		procSetEvent.Call(r.wake)
	}
}

// The idle owner waits for a command or Win32 messages, with a low-frequency
// safety wake to notice cancellation even if signaling fails.
func (r *retainedAuthSTA) pump(manager, wake uintptr) {
	// A finite fail-safe is used if signaling fails during shutdown.
	const shutdownWakeLimitMS = 5000
	for r.ctx.Err() == nil {
		select {
		case job := <-r.jobs:
			job(manager)
			continue
		default:
		}
		event, _, _ := procMsgWaitForMultipleObjectsEx.Call(1, uintptr(unsafe.Pointer(&wake)), shutdownWakeLimitMS, qsAllInput, mwmoInputAvailable)
		switch event {
		case 0, syscall.WAIT_TIMEOUT:
		case 1:
			pumpAuthProbeMessages()
		default:
			return
		}
	}
}

func (r *retainedAuthSTA) read(ctx context.Context, url, name string, timing *authsta.Timing) ([]platform.Cookie, error) {
	if err := ctx.Err(); err != nil {
		return nil, authsta.FromError(authsta.Transaction, err)
	}
	select {
	case <-r.ready:
		if err := r.waitReady(); err != nil {
			return nil, err
		}
	default:
		return nil, authsta.Reject(authsta.RetainedOwner)
	}
	if !r.busy.CompareAndSwap(false, true) {
		return nil, authsta.Reject(authsta.RetainedOwner)
	}
	defer r.busy.Store(false)
	request, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(r.ctx, cancel)
	defer stop()
	type receipt struct {
		cookies []platform.Cookie
		err     error
	}
	result := make(chan receipt, 1)
	job := func(manager uintptr) {
		if r.ctx.Err() != nil {
			cancel()
		}
		finish := timing.Begin(authsta.CookieRead)
		cookies, err := readAuthSTACookies(request, manager, url, name)
		finish()
		// A timeout can leave a late callback queued. Retire this owner
		// outside the callback instead of accepting another read.
		if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			r.cancel()
		}
		result <- receipt{cookies, err}
	}

	r.mu.Lock()
	if r.wake == 0 || r.ctx.Err() != nil {
		r.mu.Unlock()
		return nil, authsta.Reject(authsta.RetainedOwner)
	}
	r.jobs <- job
	signaled, _, _ := procSetEvent.Call(r.wake)
	if signaled == 0 {
		r.cancel()
	}
	r.mu.Unlock()

	// Wait for the owner to finish or retire even on cancellation. The UI
	// never waits here and the caller can then safely emit its trace.
	var got receipt
	select {
	case got = <-result:
	case <-r.done:
		select {
		case got = <-result:
		default:
			return nil, authsta.Reject(authsta.RetainedOwner)
		}
	}
	if got.err != nil {
		return nil, got.err
	}
	if err := request.Err(); err != nil {
		return nil, authsta.FromError(authsta.Transaction, err)
	}
	if r.ctx.Err() != nil {
		return nil, authsta.Reject(authsta.RetainedOwner)
	}
	return got.cookies, nil
}
