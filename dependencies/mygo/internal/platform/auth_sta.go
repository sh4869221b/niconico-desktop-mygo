package platform

import (
	"context"

	"github.com/egoist/mygo/internal/authsta"
)

// DiagnosticRetainedAuth carries only requests and receipts between owners.
type DiagnosticRetainedAuth struct {
	Ready func() error
	Read  func(context.Context, string, string, *authsta.Timing) ([]Cookie, error)
	Stop  func()
	Done  <-chan struct{}
}
