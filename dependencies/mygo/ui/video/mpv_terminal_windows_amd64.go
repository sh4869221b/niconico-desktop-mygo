//go:build mygo_experiment_mpv

package video

// MPVTerminal is a URL-free snapshot of the cached event and property state.
// No property query is issued when taking a snapshot.
type MPVTerminal struct {
	EndFileEvents int   `json:"end_file_events"`
	EndFileData   bool  `json:"last_end_file_data"`
	EndFileReason int32 `json:"last_end_file_reason"`
	EndFileError  int32 `json:"last_end_file_error"`
	EOFKnown      bool  `json:"eof_property_available"`
	EOF           bool  `json:"eof_reached"`
	DurationKnown bool  `json:"duration_property_available"`
	DurationMS    int64 `json:"cached_duration_ms"`
	PositionKnown bool  `json:"position_property_available"`
	PositionMS    int64 `json:"cached_position_ms"`
	Seeking       bool  `json:"seeking"`
	SeekPending   bool  `json:"seek_pending"`
	Closed        bool  `json:"engine_closed"`
	EngineError   bool  `json:"engine_error"`
}

func (s *MPVTerminal) endFile(available bool, reason, status int32) {
	s.EndFileEvents++
	s.EndFileData, s.EndFileReason, s.EndFileError = available, reason, status
}
