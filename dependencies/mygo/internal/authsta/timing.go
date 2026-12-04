package authsta

const (
	Snapshot = iota + 1
	Setup
	CookieRead
	Teardown
	HTTP
	UIQueue
	UIApply
	phaseLimit
)

// Timing records at most one complete interval per phase. Each call site
// hands off to the next worker through a channel or a synchronous UI
// dispatch. Read the result only after those handoffs have returned.
type Timing struct {
	now   func() int64
	spans [phaseLimit]interval
}

type interval struct {
	start, end int64
	present    bool
}

func NewTiming(now func() int64) *Timing { return &Timing{now: now} }

// Begin returns the matching completion hook. An unfinished phase is
// omitted, so an abandoned UI dispatch cannot look like a zero-length span.
func (t *Timing) Begin(phase int) func() {
	if t == nil || phase < Snapshot || phase >= phaseLimit {
		return func() {}
	}
	start := t.now()
	return func() {
		end := t.now()
		if start > 0 && end >= start {
			t.spans[phase] = interval{start: start, end: end, present: true}
		}
	}
}

func (t *Timing) Intervals(emit func(phase int, start, end int64)) {
	if t == nil {
		return
	}
	for phase, span := range t.spans {
		if span.present {
			emit(phase, span.start, span.end)
		}
	}
}
