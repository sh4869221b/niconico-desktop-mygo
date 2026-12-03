//go:build amd64 && mygo_mfgpudiag && !mygo_measure58 && !mygo_measure60

package windows

// MFGPURenderWindow is the child surface where D3D11 presents. It is
// obtained without calling Native, which changes surface ownership.
func (s *surface) MFGPURenderWindow() uintptr { return s.hwnd }
