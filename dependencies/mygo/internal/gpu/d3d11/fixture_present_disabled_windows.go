//go:build !mygo_avsync_fixture && (amd64 || arm64)

package d3d11

import "github.com/egoist/mygo/internal/scene"

type fixturePresentState struct{}

func (*Renderer) fixtureDraw(*scene.Scene) {}

func (fixturePresentState) present(swapChain, sync, flags uintptr, params *presentParameters) uintptr {
	return presentCall(swapChain, sync, flags, params)
}
