//go:build windows && !mygo_compare_output

package d3d11

import (
	"github.com/egoist/mygo/internal/gpu"
	"github.com/egoist/mygo/internal/scene"
)

type outputTrace struct{}

func (r *Renderer) beginOutput(int, int, float32)                      {}
func (r *Renderer) outputView(*scene.Image, uintptr)                   {}
func (r *Renderer) outputDraw(*gpu.Batch, []gpu.Instance, gpu.Scissor) {}
func (r *Renderer) finishOutput(int, int)                              {}
func (r *Renderer) closeOutput()                                       {}
func (r *Renderer) untrackedPresent()                                  {}
func (r *Renderer) outputPresent(sync, flags uintptr, params *presentParameters) uintptr {
	return presentCall(r.swapChain, sync, flags, params)
}
