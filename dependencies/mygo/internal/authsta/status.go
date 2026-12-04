// Package authsta carries sanitized status for the WebView2 STA experiment.
package authsta

import (
	"context"
	"errors"
	"fmt"
)

const (
	Bridge              = 10
	Store               = 11
	Owner               = 12
	Override            = 13
	Config              = 14
	Apartment           = 20
	HostWindow          = 21
	EnvironmentStart    = 22
	EnvironmentCallback = 23
	EnvironmentWait     = 24
	ProfileInterface    = 25
	DirectoryRead       = 26
	DirectoryMatch      = 27
	ControllerStart     = 28
	ControllerCallback  = 29
	ControllerWait      = 30
	View                = 31
	Manager             = 32
	BrowserObservation  = 33
	CookieStart         = 40
	CookieCallback      = 41
	CookieWait          = 42
	CookieProperties    = 43
	Transaction         = 44
	RetainedOwner       = 45
	Account             = 50
)

const (
	OK = iota
	Failed
	NativeCode
	PumpDeadline
	Canceled
	ContextDeadline
	Rejected
	AccountUnavailable
)

type Status struct {
	Stage, Reason int
	HRESULT       uint32
	HasHRESULT    bool
}

// Failure always discards error text. Only cancellation sentinels survive
// unwrapping, so the status cannot carry a URL, profile, or credential.
type Failure struct {
	status Status
	cause  error
}

func (f *Failure) Error() string {
	return fmt.Sprintf("authentication STA stage %d reason %d", f.status.Stage, f.status.Reason)
}

func (f *Failure) Unwrap() error { return f.cause }

func Reject(stage int) error { return &Failure{status: Status{Stage: stage, Reason: Rejected}} }

func FromError(stage int, err error) *Failure {
	var coded interface{ HRESULT() uint32 }
	status := Status{Stage: stage, Reason: Failed}
	switch {
	case errors.Is(err, context.Canceled):
		status.Reason = Canceled
		return &Failure{status: status, cause: context.Canceled}
	case errors.Is(err, context.DeadlineExceeded):
		status.Reason = ContextDeadline
		return &Failure{status: status, cause: context.DeadlineExceeded}
	case errors.As(err, &coded):
		status.Reason = NativeCode
		status.HRESULT = coded.HRESULT()
		status.HasHRESULT = true
	}
	return &Failure{status: status}
}

func Timeout(stage int) error {
	return &Failure{status: Status{Stage: stage, Reason: PumpDeadline}}
}

func Details(stage int, err error) Status {
	if err == nil {
		return Status{Stage: stage}
	}
	var failure *Failure
	if errors.As(err, &failure) {
		return failure.status
	}
	return FromError(stage, err).status
}
