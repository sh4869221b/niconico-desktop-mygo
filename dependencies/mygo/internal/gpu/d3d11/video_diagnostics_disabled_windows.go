//go:build !mygo_frameserver || mygo_measure58

package d3d11

import "github.com/egoist/mygo/internal/scene"

func (*Renderer) noteSharedVideoOpen(*scene.Surface) {}
func noteSharedVideoView(*scene.Surface, bool)       {}
