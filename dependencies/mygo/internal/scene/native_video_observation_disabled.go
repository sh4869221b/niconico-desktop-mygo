//go:build !windows || !mygo_mf_threadtime

package scene

type nativeVideoObservation = struct{}

func (*Surface) ObserveMFNativeSize(uint32, uint32, bool) {}
