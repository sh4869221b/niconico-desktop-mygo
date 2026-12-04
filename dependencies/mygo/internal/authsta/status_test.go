package authsta

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

type testHRESULT uint32

func (e testHRESULT) Error() string   { return "synthetic private detail" }
func (e testHRESULT) HRESULT() uint32 { return uint32(e) }

func TestNumericStatus(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want Status
	}{
		{"complete", nil, Status{Stage: Account}},
		{"native", FromError(ControllerStart, fmt.Errorf("wrapped synthetic private detail: %w", testHRESULT(0x8007139f))), Status{Stage: ControllerStart, Reason: NativeCode, HRESULT: 0x8007139f, HasHRESULT: true}},
		{"native zero", FromError(CookieCallback, testHRESULT(0)), Status{Stage: CookieCallback, Reason: NativeCode, HasHRESULT: true}},
		{"unclassified", FromError(EnvironmentStart, errors.New("synthetic private detail")), Status{Stage: EnvironmentStart, Reason: Failed}},
		{"local timeout", Timeout(EnvironmentWait), Status{Stage: EnvironmentWait, Reason: PumpDeadline}},
		{"canceled", FromError(CookieStart, context.Canceled), Status{Stage: CookieStart, Reason: Canceled}},
		{"context deadline", context.DeadlineExceeded, Status{Stage: Account, Reason: ContextDeadline}},
		{"different data directory", Reject(DirectoryMatch), Status{Stage: DirectoryMatch, Reason: Rejected}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Details(Account, tc.err); got != tc.want {
				t.Fatalf("status = %+v, want %+v", got, tc.want)
			}
			if tc.err != nil && strings.Contains(tc.err.Error(), "synthetic private detail") {
				t.Fatal("error exposed the original text")
			}
		})
	}
	if !errors.Is(FromError(Transaction, context.Canceled), context.Canceled) {
		t.Fatal("sanitizing a cancellation lost the sentinel")
	}
}
