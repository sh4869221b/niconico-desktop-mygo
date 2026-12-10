//go:build linux && !android && (amd64 || arm64) && mygo_gstreamer_probe

package video

func makeGStreamerProbeVideo(string, GStreamerProbeDecoder) *gstProbeVideo { return nil }

func configureGStreamerProbeDecoder(string) (GStreamerProbeDecoder, error) {
	return GStreamerProbeDecoder{}, nil
}
