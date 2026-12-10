//go:build mygo_gstreamer_probe && ((linux && !android && (amd64 || arm64)) || (windows && amd64))

package ui

// GStreamerProbeFrame renders one ordinary frame of the Tester's view.
// The usual settlement loop may render up to 20 frames back to back
// while the media clock continues, skipping a short observation window.
func (t *Tester) GStreamerProbeFrame() {
	t.frameAt = t.Now()
	t.h.requested.Store(false)
	t.h.invalidated.Store(false)
	t.runLater()
	t.rt.runFrame()
}
