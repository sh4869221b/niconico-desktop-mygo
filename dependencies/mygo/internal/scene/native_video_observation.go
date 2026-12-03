//go:build windows && mygo_mf_threadtime

package scene

type nativeVideoObservation struct {
	MFNativeSize [2]uint32
}

// ObserveMFNativeSize carries the Media Engine native-size result with
// the frame that was successfully transferred. Stock MF and its renderer
// use the same UI thread.
func (s *Surface) ObserveMFNativeSize(w, h uint32, valid bool) {
	s.MFNativeSize = [2]uint32{}
	if valid && w != 0 && h != 0 {
		s.MFNativeSize = [2]uint32{w, h}
	}
}
