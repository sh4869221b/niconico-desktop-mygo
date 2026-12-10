//go:build !windows || !mygo_avsync_fixture

package ui

import (
	"github.com/egoist/mygo/internal/media"
	"github.com/egoist/mygo/internal/scene"
)

func inspectFixtureAVFrame(*videoEngine, media.Picture, *scene.Image) {}
func submitFixtureAVFrame(*scene.Scene)                               {}
