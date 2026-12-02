//go:build mygo_compare_output && (amd64 || arm64)

package ui

import (
	"github.com/egoist/mygo/compareoutput"
	"github.com/egoist/mygo/internal/scene"
)

func outputSelectedVideo(image *scene.Image) {
	if tr := compareoutput.Active(); tr != nil && tr.MF != nil {
		if image.Surface == nil {
			tr.MF.Select(0, image.ID(), image.Version(), compareoutput.Tick())
			return
		}
		tr.MF.Select(image.Surface.NativeID, image.ID(), image.Version(), compareoutput.Tick())
	}
}

func outputRendererFallback() {
	if tr := compareoutput.Active(); tr != nil && tr.MF != nil && tr.Bound {
		tr.Fail("mf-renderer-fallback")
	}
}
