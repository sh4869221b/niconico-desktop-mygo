//go:build !windows || (!amd64 && !arm64) || !mygo_compare_output

package ui

import "github.com/egoist/mygo/internal/scene"

func outputSelectedVideo(*scene.Image) {}
func outputRendererFallback()          {}
