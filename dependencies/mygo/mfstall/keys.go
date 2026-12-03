//go:build mygo_mf_stall_observer

package mfstall

// ReaderKeyObservation is the last app-observed renderer key lifecycle
// for one shared texture. The driver and GPU can still have pending work.
type ReaderKeyObservation struct {
	State         string `json:"state"`
	AcquireFromNS int64  `json:"acquire_from_ns,omitempty"`
	AcquireToNS   int64  `json:"acquire_to_ns,omitempty"`
	ReleaseFromNS int64  `json:"release_from_ns,omitempty"`
	ReleaseToNS   int64  `json:"release_to_ns,omitempty"`
	AcquireHR     uint32 `json:"acquire_result"`
	ReleaseHR     uint32 `json:"release_result"`
}

// readerKey requires the recorder lock. Every texture has its own lifetime
// ID, so a new surface cannot inherit stale ownership evidence.
func (r *Recorder) readerKey(resource uint64) *ReaderKeyObservation {
	if r.flight != nil && r.guest {
		for i, id := range r.targetResources[:r.resourceCount] {
			if id == resource {
				return &r.flight.readerKeys[i]
			}
		}
	}
	return nil
}

func (s *ReaderKeyObservation) begin(stage Stage, at int64) {
	switch stage {
	case ReadKey:
		switch s.State {
		case "", "released", "acquire-failed":
			*s = ReaderKeyObservation{State: "acquire-in-flight", AcquireFromNS: at}
		default:
			s.State = "ambiguous"
		}
	case ReadRelease:
		if s.State != "acquired" || at < s.AcquireToNS {
			s.State = "ambiguous"
			return
		}
		s.State, s.ReleaseFromNS = "release-in-flight", at
	}
}

func (s *ReaderKeyObservation) end(stage Stage, start, end int64, hr uint32) {
	if s.State == "ambiguous" {
		return
	}
	switch stage {
	case ReadKey:
		if s.State != "acquire-in-flight" || s.AcquireFromNS != start || end < start {
			s.State = "ambiguous"
			return
		}
		s.AcquireToNS, s.AcquireHR = end, hr
		s.State = "acquire-failed"
		if hr == 0 {
			s.State = "acquired"
		}
	case ReadRelease:
		if s.State != "release-in-flight" || s.ReleaseFromNS != start || end < start {
			s.State = "ambiguous"
			return
		}
		s.ReleaseToNS, s.ReleaseHR = end, hr
		s.State = "release-failed"
		if hr == 0 {
			s.State = "released"
		}
	}
}
