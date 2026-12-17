package ui

// SliderScrub holds a horizontal slider's pointer preview until the primary
// button is released. Keep one per control, on the UI thread.
type SliderScrub struct {
	value   float64
	held    bool
	pending bool
	preview *Signal[scrubPreview]
}

// Cancel discards a preview or an unapplied release, for instance when the
// application changes the position by another route.
type scrubPreview struct {
	value float64
	valid bool
}

func (s *SliderScrub) Cancel() {
	s.value, s.held, s.pending = 0, false, false
	s.publish()
}

func (s *SliderScrub) publish() {
	if s.preview != nil {
		s.preview.Set(scrubPreview{s.value, s.held || s.pending})
	}
}

// Preview returns the position shown during a press or awaiting commit.
func (s *SliderScrub) Preview() (float64, bool) {
	if s.preview == nil {
		s.preview = NewSignal(scrubPreview{s.value, s.held || s.pending})
	}
	value := s.preview.Get()
	return value.value, value.valid
}

// Commit returns the released position once. Call it after processing other
// controls that can supersede the gesture.
func (s *SliderScrub) Commit() (float64, bool) {
	v, pending := s.value, s.pending
	s.pending = false
	s.publish()
	return v, pending
}

// ScrubSlider previews a pointer gesture and commits it through onRelease.
// Keyboard and accessibility actions update value through OnChange.
func ScrubSlider(value *Signal[float64], lo, hi float64, scrub *SliderScrub, keyStep, pageStep float64, onRelease func()) Element {
	return sliderWithScrub(cur(), value, lo, hi, 0, keyStep, pageStep, scrub, onRelease)
}
