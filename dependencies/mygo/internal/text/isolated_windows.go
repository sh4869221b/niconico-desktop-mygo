//go:build amd64 || arm64

package text

// IsolatedSystemFonts makes an extent-only system with its own DirectWrite
// factory. It uses the system font collection and the usual layout engine.
func IsolatedSystemFonts() (*System, func()) {
	if !CanIsolateSystemFonts() || !rendererReady.Load() {
		return nil, nil
	}
	e, err := newDWrite(factoryTypeIsolated)
	if err != nil {
		return nil, nil
	}
	s := newSystem()
	// No app font registration, font loading listener, or shared cleanup lock.
	s.eng = e
	return s, e.close
}
