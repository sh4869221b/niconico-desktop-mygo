//go:build linux && !android && (amd64 || arm64) && mygo_gstreamer_probe

package video

func makeGStreamerProbeVideo(string) *gstProbeVideo { return nil }
