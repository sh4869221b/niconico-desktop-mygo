//go:build windows && amd64 && !mygo_nowebview && mygo_auth_sta_canary

package windows

import (
	"context"
	"errors"
	"testing"

	"github.com/egoist/mygo/internal/authsta"
	"github.com/egoist/mygo/internal/platform"
)

func TestAuthSTALateCookieCompletionDiscarded(t *testing.T) {
	for _, cancelDuringWait := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		var complete func(uintptr, uintptr)
		decoded := 0
		rows, err := awaitAuthSTACookies(ctx, func(fn func(uintptr, uintptr)) uintptr {
			complete = fn
			return 0
		}, func(ready func() bool) error {
			if cancelDuringWait {
				cancel()
				complete(0, 1)
				if !ready() {
					t.Error("canceled callback did not finish the wait")
				}
				return nil
			}
			return errors.New("synthetic timeout")
		}, func(uintptr) ([]platform.Cookie, error) {
			decoded++
			return []platform.Cookie{{Name: "synthetic"}}, nil
		})
		complete(0, 1)
		if cancelDuringWait {
			if !errors.Is(err, context.Canceled) {
				t.Errorf("canceled read returned %v", err)
			}
		} else if status := authsta.Details(authsta.Transaction, err); status.Stage != authsta.CookieWait || status.Reason != authsta.PumpDeadline {
			t.Errorf("timeout returned %+v", status)
		}
		if decoded != 0 || len(rows) != 0 {
			t.Error("a canceled, timed-out or late callback decoded a result")
		}
		cancel()
	}
}

func TestAuthSTABusyOrUnreadyOwnerRejectsRead(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r := &retainedAuthSTA{ctx: ctx, ready: make(chan struct{})}
	check := func() {
		t.Helper()
		rows, err := r.read(t.Context(), "", "", nil)
		if status := authsta.Details(authsta.Transaction, err); len(rows) != 0 || status.Stage != authsta.RetainedOwner || status.Reason != authsta.Rejected {
			t.Fatalf("unexpected retained read: %+v", status)
		}
	}
	check()
	close(r.ready)
	r.busy.Store(true)
	check()
	r.busy.Store(false)
	cancel()
	check()
}
