//go:build !mygo_compare_native_ui

package main

import "github.com/egoist/mygo/ui"

type nativeGeometryProbe struct{}
type nativeGeometryPaint struct{}

const nativeGeometryPanel, nativeGeometryList, nativeGeometryOverlay = 0, 1, 2

func (b *browser) configureNativeGeometry() error { return nil }
func (b *browser) captureNativeGeometry(*ui.Context, *nativePlayer, ui.Element) *nativeGeometryPaint {
	return nil
}
func (*nativeGeometryPaint) observeVideo(ui.Element, *ui.VideoPlayer) {}
func (*nativeGeometryPaint) observeBox(ui.Element, int)               {}
