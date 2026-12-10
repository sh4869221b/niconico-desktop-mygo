//go:build mygo_frameserver && !mygo_measure58

package ui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/internal/media"
	"github.com/egoist/mygo/internal/scene"
)

type workerReadbackProbe struct {
	media.Engine
	calls int
}

func (e *workerReadbackProbe) ProbeReadback() { e.calls++ }

func TestVideoStartReadbackUsesWorkerProbe(t *testing.T) {
	worker := &workerReadbackProbe{}
	var delivery scene.VideoDelivery
	delivery.Start(time.Now(), true)
	shared := &scene.Surface{}
	shared.Delivery = &delivery
	rgbaCalls := 0
	picture := media.Picture{Surface: shared, RGBA: func([]byte) []byte {
		rgbaCalls++
		return []byte{0, 0, 0, 255}
	}}
	probeStartVideoReadback(worker, picture, false)
	probeStartVideoReadback(worker, picture, true)
	probeStartVideoReadback(worker, picture, true)
	if worker.calls != 1 || rgbaCalls != 0 || delivery.Summary().ProbeRGBA {
		t.Fatalf("worker probe: calls=%d regular RGBA=%d result=%+v", worker.calls, rgbaCalls, delivery.Summary())
	}
	var syncDelivery scene.VideoDelivery
	syncDelivery.Start(time.Now(), true)
	shared.Delivery = &syncDelivery
	probeStartVideoReadback(nil, picture, true)
	probeStartVideoReadback(nil, picture, true)
	if rgbaCalls != 1 || !syncDelivery.Summary().ProbeRGBA {
		t.Fatalf("synchronous probe: regular RGBA=%d result=%+v", rgbaCalls, syncDelivery.Summary())
	}
}
