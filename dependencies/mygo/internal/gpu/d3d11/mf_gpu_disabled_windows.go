//go:build !amd64 || !mygo_mfgpudiag || mygo_measure58 || mygo_measure60

package d3d11

import "github.com/egoist/mygo/internal/scene"

type mfGPUView = struct{}

func (*Renderer) pumpMFCopy(*scene.Scene) (bool, error)   { return false, nil }
func (*Renderer) mfCopyView(*scene.Image) (uintptr, bool) { return 0, false }
func (*Renderer) releaseMFCopies()                        {}

func (*Renderer) noteMFEmptySubmission() {}
