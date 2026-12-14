//go:build mygo_measure58

package ui

// ObserveMeasure58Frame records presented frames without requesting another.
// OnFrame would keep an idle paused player awake during the control trial.
func ObserveMeasure58Frame(fn func()) {
	Current().e.afterFrame(func() {
		if fn != nil {
			fn()
		}
	})
	OnCleanup(func() { fn = nil })
}
