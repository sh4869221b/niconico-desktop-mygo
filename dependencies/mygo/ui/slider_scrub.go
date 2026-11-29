package ui

// SliderScrub holds a horizontal slider's pointer preview until the primary
// button is released. Keep one per control, on the UI thread.
type SliderScrub struct {
	value   float64
	held    bool
	pending bool
}

// Cancel discards a preview or an unapplied release, for instance when the
// application changes the position by another route.
func (s *SliderScrub) Cancel() { *s = SliderScrub{} }

// Preview returns the position shown during a press or awaiting commit.
func (s *SliderScrub) Preview() (float64, bool) { return s.value, s.held || s.pending }

// Commit returns the released position once. Call it after processing other
// controls that can supersede the gesture.
func (s *SliderScrub) Commit() (float64, bool) {
	v, pending := s.value, s.pending
	s.pending = false
	return v, pending
}

// ScrubSlider shows a pointer preview and records the final release in scrub.
// Keyboard and accessibility actions change *value as for Slider, and cancel
// any pointer gesture. Read Changed for those actions and scrub.Commit for
// the pointer. A canceled pointer release discards the preview.
func ScrubSlider(c *Context, value *float64, lo, hi float64, scrub *SliderScrub) Element {
	ctx := c.build()
	if ctx == nil {
		return Element{}
	}
	ctx.rt.beginBuild()
	e := slider(ctx, value, lo, hi, 0, scrub)
	ctx.rt.endBuild()
	return wrapElement(e)
}

func (s *SliderScrub) input(st *state, lo, hi float64, ev InputEvent) bool {
	if ev.Button != 0 {
		return false
	}
	switch ev.Kind {
	case InputPointerDown:
		s.held, s.pending = st.cw > 0, false
	case InputPointerMove:
	case InputPointerUp:
		if ev.Canceled {
			s.Cancel()
			return true
		}
	default:
		return false
	}
	if !s.held || st.cw <= 0 {
		s.Cancel()
		return false
	}
	s.value = horizontalSliderValue(st, ev.X, lo, hi, st.rtl)
	if ev.Kind == InputPointerUp {
		s.held, s.pending = false, true
	}
	return true
}
