//go:build amd64 && mygo_mfgpudiag && !mygo_measure58 && !mygo_measure60

package ui

// MFGPURenderWindow identifies the DXGI target in this diagnostic build.
// The handle is for in-process scoping and must not be logged.
func (c *Context) MFGPURenderWindow() uintptr {
	ctx := c.build()
	if ctx == nil {
		return 0
	}
	h, ok := ctx.rt.host.(*windowHost)
	if !ok {
		return 0
	}
	s, ok := h.conn.Surface.(interface{ MFGPURenderWindow() uintptr })
	if !ok {
		return 0
	}
	return s.MFGPURenderWindow()
}

// MFGPUDisplayHz samples the selected Windows display mode.
func (c *Context) MFGPUDisplayHz() float32 {
	ctx := c.build()
	if ctx == nil {
		return 0
	}
	h, ok := ctx.rt.host.(*windowHost)
	if !ok {
		return 0
	}
	return h.refreshRate()
}
