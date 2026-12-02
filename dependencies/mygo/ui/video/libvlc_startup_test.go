//go:build mygo_libvlc && (windows || linux) && (amd64 || arm64)

package video

import (
	"strings"
	"testing"
)

func TestLibVLCStartupReportKeepsOnlyFixedResults(t *testing.T) {
	d := &vlcStartup{}
	e := &vlcEngine{diagnostic: d}
	const location = "http://127.0.0.1:8111/fixture.m3u8"
	other := append([]byte(location+"-different"), 0)
	freed := false
	probe := vlcStartupAPI{
		moduleExists: func(name string) bool { return name != "http" },
		mrl:          func(uintptr) *byte { return &other[0] },
		free:         func(*byte) { freed = true },
		getMedia:     func(uintptr) uintptr { return 40 },
		getStats: func(_ uintptr, stats *vlcMediaStats) int32 {
			stats[0], stats[2], stats[6] = 123, 456, 789
			return 1
		},
	}
	d.checkModules(probe)
	d.verifyMRL(probe, 40, location)
	d.verifyMedia(probe, 90, 40, func(actual uintptr) {
		if actual != 40 {
			t.Errorf("released %d, want 40", actual)
		}
	})
	d.sample(probe, 40, vlcOpening)
	probe.getStats = func(uintptr, *vlcMediaStats) int32 { return 1 }
	d.sample(probe, 40, vlcPlaying)

	if !freed {
		t.Fatal("native MRL must be released")
	}
	report := e.startupSummary()
	for _, want := range []string{"catalog=http:false", "mrl=different", "media=match", "state=playing",
		"stats=available", "input=true", "demux=true", "decoded=true", "frame=false"} {
		if !strings.Contains(report, want) {
			t.Errorf("report does not contain %q", want)
		}
	}
	for _, private := range []string{location, string(other[:len(other)-1]), "123", "456", "789"} {
		if strings.Contains(report, private) {
			t.Error("report included resource details")
		}
	}
}
