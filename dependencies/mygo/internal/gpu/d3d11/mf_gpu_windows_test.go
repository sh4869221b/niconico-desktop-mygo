//go:build amd64 && mygo_mfgpudiag && !mygo_measure58 && !mygo_measure60

package d3d11

import (
	"testing"

	"github.com/egoist/mygo/internal/mfgpuownership"
	"github.com/egoist/mygo/internal/scene"
)

func TestMFGPUPrivateViewRequiresCompletedCurrentTicket(t *testing.T) {
	input := &mfgpuownership.Input{}
	img := scene.NewImageRGBA(1, 1, nil)
	img.Surface = scene.NewMFGPUSurface(input)
	var r Renderer
	r.mfGPU.input = input
	r.mfGPU.dest[0].srv = 10 // Sentinel only. The view selection does not call D3D.
	wrote, ok := input.BeginWrite()
	if !ok || !input.Written(wrote) {
		t.Fatal("producer ticket was refused")
	}
	if _, ok := r.mfGPU.reader.Begin(&input.Queue); !ok {
		t.Fatal("reader ticket was refused")
	}
	if view, owned := r.mfCopyView(img); !owned || view != 0 {
		t.Fatal("pending first copy opened a private view")
	}
	complete, accepted := r.mfGPU.reader.Complete(&input.Queue)
	if !accepted {
		t.Fatal("current completion was refused")
	}
	r.mfGPU.visible = complete
	if view, owned := r.mfCopyView(img); !owned || view != 10 {
		t.Fatal("completed copy did not open its private view")
	}
	input.Seek()
	if view, owned := r.mfCopyView(img); !owned || view != 0 {
		t.Fatal("old private view remained eligible after seek")
	}
}
