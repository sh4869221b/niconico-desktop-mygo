//go:build (amd64 || arm64) && (!mygo_frameserver || mygo_measure58)

package video

import "github.com/egoist/mygo/internal/media"

func newEngine(s source) (media.Engine, error) {
	return newDefaultMFEngine(s, nil)
}
