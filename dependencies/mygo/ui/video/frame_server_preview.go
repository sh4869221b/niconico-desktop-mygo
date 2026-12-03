//go:build mygo_frameserver

package video

import (
	"time"

	"github.com/egoist/mygo/internal/media"
	"github.com/egoist/mygo/internal/mfownedperf"
)

// frameServerPreview is used only by the generated-media fixture. All
// fields are protected by the frame server mutex. This clock is for drawing
// comments only. No seek, history, A/V or first-picture gate consumes it.
type frameServerPreview struct {
	revision  uint64
	previous  frameServerSample
	anchored  bool
	delivered uint64
	closeErr  error
}

const frameServerPreviewLifetime = 250 * time.Millisecond

func (p *frameServerPreview) invalidate() {
	p.revision++
	p.anchored = false
	p.previous = frameServerSample{}
}

func (p *frameServerPreview) sample(revision uint64, next frameServerSample) {
	if p.revision != revision {
		return
	}
	p.anchored = false
	if !next.confirmed || !next.playing || next.state != media.Ready || next.taken.IsZero() ||
		next.confirmedAt < 0 || next.duration <= next.confirmedAt {
		p.previous = frameServerSample{}
		return
	}
	elapsed := next.taken.Sub(p.previous.taken)
	moved := next.confirmedAt - p.previous.confirmedAt
	const tolerance = 20 * time.Millisecond
	p.anchored = elapsed >= 8*time.Millisecond && elapsed <= 80*time.Millisecond &&
		moved > 0 && moved >= elapsed-tolerance && moved <= elapsed+tolerance
	p.previous = next
}

func (p *frameServerPreview) estimate(now time.Time) (time.Duration, bool) {
	elapsed := now.Sub(p.previous.taken)
	if !p.anchored || elapsed < 0 || elapsed > frameServerPreviewLifetime {
		return 0, false
	}
	return p.previous.confirmedAt + min(elapsed, p.previous.duration-p.previous.confirmedAt), true
}

// The worker reads back its own texture before publishing. The scene sees
// only immutable Go pixels; no UI consumer can reach the MF resource or
// its staging texture. Restrict the extra copy to bounded generated videos.
func immutableFixturePicture(pic media.Picture) media.Picture {
	width, height := 640, 360
	if mfownedperf.Owner() {
		width, height = 1920, 1080
	}
	if pic.RGBA == nil || pic.W <= 0 || pic.H <= 0 || pic.W > width || pic.H > height {
		return media.Picture{}
	}
	pixels := pic.RGBA(nil)
	if len(pixels) != 4*pic.W*pic.H {
		return media.Picture{}
	}
	return media.Picture{W: pic.W, H: pic.H, RGBA: func(dst []byte) []byte {
		started := mfownedperf.Stamp()
		dst = append(dst[:0], pixels...)
		mfownedperf.Done(mfownedperf.BitmapCopy, started, uint64(len(pixels)), true)
		return dst
	}}
}
