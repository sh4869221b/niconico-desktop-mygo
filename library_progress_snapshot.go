package main

import (
	"bytes"
	"slices"
	"time"
)

const maxProgressSnapshotBytes = 128 << 10

type libraryProgress struct {
	key               string
	visit             time.Time
	seconds, duration float64
	completed         bool
}

func (s libraryProgress) index(history []entry) int {
	return slices.IndexFunc(history, func(e entry) bool { return e.URL == s.key && e.LastViewedAt.Equal(s.visit) })
}

func (s libraryProgress) samePosition(e entry) bool {
	return e.PositionKnown && e.PositionSeconds == s.seconds && e.DurationSeconds == s.duration && e.Completed == s.completed
}

func (s libraryProgress) recorded(history []entry) bool {
	i := s.index(history)
	return i >= 0 && s.samePosition(history[i])
}

// The worker keeps one bounded, freshly read byte sequence. A match proves
// both that the requested sample is on disk and that the previously published
// library is still current. No parsed data or file timestamps are cached.
type libraryProgressSnapshot struct {
	progress libraryProgress
	raw      []byte
}

func (s libraryProgressSnapshot) matches(progress libraryProgress, raw []byte) bool {
	return s.raw != nil && s.progress == progress && bytes.Equal(s.raw, raw)
}
