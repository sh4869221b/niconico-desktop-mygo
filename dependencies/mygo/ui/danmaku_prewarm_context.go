//go:build mygo_danmaku_prewarm

package ui

// PrewarmTextScale exposes the scale in use before a diagnostic overlay
// adopts measurements queued by its previous paint.
func (c *Context) PrewarmTextScale() float32 {
	if rt := c.runtime(); rt != nil {
		_, _, scale := rt.size()
		return scale
	}
	return 0
}
