//go:build !windows || !mygo_avsync_fixture || (!amd64 && !arm64)

package ui

import "github.com/egoist/mygo/internal/media"

func inspectFixturePresent(*videoEngine, *Bitmap, media.Picture) {}
