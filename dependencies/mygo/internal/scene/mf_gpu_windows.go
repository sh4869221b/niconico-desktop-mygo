//go:build amd64 && mygo_mfgpudiag && !mygo_measure58 && !mygo_measure60

package scene

import "github.com/egoist/mygo/internal/mfgpuownership"

type mfGPUSurface struct{ MFInput *mfgpuownership.Input }

func NewMFGPUSurface(input *mfgpuownership.Input) *Surface {
	return &Surface{mfGPUSurface: mfGPUSurface{MFInput: input}, Format: SurfaceBGRA}
}
