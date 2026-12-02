package video

// MPVTerminal is a URL-free snapshot of the cached event and property state.
// No property query is issued when taking a snapshot.
type MPVTerminal struct {
	Cache         *MPVCacheTimeline `json:"demux_cache_timeline,omitempty"`
	EOFTrueNS     *int64            `json:"eof_true_observed_ns,omitempty"`
	EndFileNS     *int64            `json:"end_file_observed_ns,omitempty"`
	ClosedNS      *int64            `json:"close_observed_ns,omitempty"`
	SnapshotNS    int64             `json:"snapshot_ns"`
	EndFileEvents int               `json:"end_file_events"`
	EndFileData   bool              `json:"last_end_file_data"`
	EndFileReason int32             `json:"last_end_file_reason"`
	EndFileError  int32             `json:"last_end_file_error"`
	EOFKnown      bool              `json:"eof_property_available"`
	EOF           bool              `json:"eof_reached"`
	DurationKnown bool              `json:"duration_property_available"`
	DurationMS    int64             `json:"cached_duration_ms"`
	PositionKnown bool              `json:"position_property_available"`
	PositionMS    int64             `json:"cached_position_ms"`
	Seeking       bool              `json:"seeking"`
	SeekPending   bool              `json:"seek_pending"`
	Closed        bool              `json:"engine_closed"`
	EngineError   bool              `json:"engine_error"`
}

func (s *MPVTerminal) endFile(available bool, reason, status int32) {
	s.EndFileEvents++
	s.EndFileData, s.EndFileReason, s.EndFileError = available, reason, status
}

// MPVCacheTimeline contains sampled demux estimates. It retains milestones
// rather than a chronological trace or any libmpv strings.
type MPVCacheTimeline struct {
	VideoGPUWrites    uint64          `json:"video_gpu_writes"`
	Requests          int             `json:"requests"`
	Samples           int             `json:"valid_samples"`
	Unavailable       int             `json:"unavailable_samples"`
	Pending           bool            `json:"sample_pending"`
	Unsupported       bool            `json:"sampling_unsupported"`
	MaxReplyNS        int64           `json:"max_async_reply_ns"`
	PlaybackRestartNS *int64          `json:"first_playback_restart_observed_ns,omitempty"`
	LastAudioNS       *int64          `json:"last_audio_pts_observed_ns,omitempty"`
	LastAudioMS       *int64          `json:"last_audio_pts_ms,omitempty"`
	FirstReaderEOF    *MPVCacheSample `json:"first_reader_eof,omitempty"`
	Latest            *MPVCacheSample `json:"latest,omitempty"`
	MaxAudioEndMS     *int64          `json:"max_audio_cache_end_ms,omitempty"`
	MaxVideoEndMS     *int64          `json:"max_video_cache_end_ms,omitempty"`
}

type MPVCacheSample struct {
	ObservedNS   int64          `json:"observed_ns"`
	AppCursorMS  *int64         `json:"last_player_cursor_ms,omitempty"`
	ReaderEOF    bool           `json:"reader_eof"`
	EOFCached    *bool          `json:"eof_cached,omitempty"`
	ForwardBytes *int64         `json:"forward_bytes,omitempty"`
	Audio        *MPVCacheTrack `json:"audio,omitempty"`
	Video        *MPVCacheTrack `json:"video,omitempty"`
}

type MPVCacheTrack struct {
	ReaderMS *int64 `json:"reader_pts_ms,omitempty"`
	EndMS    *int64 `json:"cache_end_ms,omitempty"`
}

func (t *MPVCacheTimeline) record(s *MPVCacheSample) {
	t.Samples++
	t.Latest = s
	if s.ReaderEOF && t.FirstReaderEOF == nil {
		t.FirstReaderEOF = s
	}
	if s.Audio != nil && s.Audio.EndMS != nil && (t.MaxAudioEndMS == nil || *s.Audio.EndMS > *t.MaxAudioEndMS) {
		t.MaxAudioEndMS = s.Audio.EndMS
	}
	if s.Video != nil && s.Video.EndMS != nil && (t.MaxVideoEndMS == nil || *s.Video.EndMS > *t.MaxVideoEndMS) {
		t.MaxVideoEndMS = s.Video.EndMS
	}
}
