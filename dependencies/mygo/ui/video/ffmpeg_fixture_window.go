package video

import (
	"context"
	"time"
)

// FFmpegVideoSeekWindow is a synthetic fixture input. Context is derived
// from the playback generation and also ends if the window cannot be read.
type FFmpegVideoSeekWindow struct {
	Context  context.Context
	Input    string
	Close    func()
	FirstPTS time.Duration
}
