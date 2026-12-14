//go:build mygo_danmaku_render

package ui

import "github.com/egoist/mygo/internal/scene"

// LastTestScene exposes the just-rendered glyphs to the comparison build.
func (t *Tester) LastTestScene() *scene.Scene { return t.h.last }
