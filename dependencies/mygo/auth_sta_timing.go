package mygo

import "github.com/egoist/mygo/internal/authsta"

// DiagnosticAuthSTATiming holds QPC intervals for one dedicated login check.
type DiagnosticAuthSTATiming = authsta.Timing

const (
	DiagnosticAuthSnapshot = authsta.Snapshot
	DiagnosticAuthHTTP     = authsta.HTTP
	DiagnosticAuthUIQueue  = authsta.UIQueue
	DiagnosticAuthUIApply  = authsta.UIApply
)

func NewDiagnosticAuthSTATiming(now func() int64) *DiagnosticAuthSTATiming {
	return authsta.NewTiming(now)
}
