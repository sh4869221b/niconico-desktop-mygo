//go:build mygo_frameserver && !mygo_measure58

package d3d11

import (
	"github.com/egoist/mygo/internal/gpu/d3d11/device"
	"github.com/egoist/mygo/internal/scene"
)

func (r *Renderer) noteSharedVideoOpen(s *scene.Surface) {
	if s.Delivery != nil {
		s.Delivery.Opened(device.VideoAdapterOf(r.device, r.warp))
	}
}

func noteSharedVideoView(s *scene.Surface, ok bool) {
	if s.Delivery != nil {
		s.Delivery.View(ok)
	}
}
