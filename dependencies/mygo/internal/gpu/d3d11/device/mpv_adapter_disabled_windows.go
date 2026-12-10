//go:build !mygo_experiment_mpv || !amd64

package device

const TraceMPVSurface = false

func ObserveMPVSurface(uintptr, uint64) {}
