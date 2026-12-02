//go:build mygo_libvlc && (windows || linux) && (amd64 || arm64)

package video

import (
	"fmt"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

// Only fixed stage names and results belong here. Never store locations,
// filenames, native errors, VLC log strings, or media data in this report.
type vlcStartup struct {
	mu sync.Mutex
	vlcStartupStatus
}

type vlcStartupStatus struct {
	step, mrl, media, play, state, stats string
	bundle, core, catalog                string
	win32                                uint32
	input, demux, video                  bool
}

func (d *vlcStartup) update(fn func(*vlcStartupStatus)) {
	if d != nil {
		d.mu.Lock()
		fn(&d.vlcStartupStatus)
		d.mu.Unlock()
	}
}

func (d *vlcStartup) step(name string) {
	d.update(func(s *vlcStartupStatus) { s.step = name })
}

func (e *vlcEngine) startupSummary() string {
	e.mu.Lock()
	frame := e.displays != 0
	e.mu.Unlock()
	d := e.diagnostic
	d.mu.Lock()
	s := d.vlcStartupStatus
	d.mu.Unlock()
	text := fmt.Sprintf("LibVLC startup / step=%s mrl=%s media=%s play=%s state=%s stats=%s input=%t demux=%t decoded=%t frame=%t",
		s.step, s.mrl, s.media, s.play, s.state, s.stats, s.input, s.demux, s.video, frame)
	if s.bundle != "" {
		text += " / " + s.bundle + " core=" + s.core
	}
	text += " / catalog=" + s.catalog
	if s.win32 != 0 {
		text += fmt.Sprintf(" win32=%d", s.win32)
	}
	return text
}

// The C struct has fifteen 32-bit fields (int or float). This report uses
// only the counters in fields 0, 2 and 6.
type vlcMediaStats [15]int32

type vlcStartupAPI struct {
	moduleExists func(string) bool
	mrl          func(uintptr) *byte
	free         func(*byte)
	getMedia     func(uintptr) uintptr
	getStats     func(uintptr, *vlcMediaStats) int32
}

func (d *vlcStartup) bind(lookup func(string) (uintptr, error)) vlcStartupAPI {
	var a vlcStartupAPI
	if d != nil {
		if addr, err := lookup("module_exists"); err == nil {
			purego.RegisterFunc(&a.moduleExists, addr)
		}
		bindVLCSymbols(lookup, []vlcSymbol{
			{"media_get_mrl", &a.mrl}, {"free", &a.free}, {"media_player_get_media", &a.getMedia},
			{"media_get_stats", &a.getStats},
		}, false)
		if a.getStats == nil {
			d.update(func(s *vlcStartupStatus) { s.stats = "unavailable" })
		}
	}
	return a
}

func (d *vlcStartup) checkModules(a vlcStartupAPI) {
	if a.moduleExists == nil {
		return
	}
	d.step("plugin-catalog")
	catalog := fmt.Sprintf("http:%t adaptive:%t ts:%t vmem:%t",
		a.moduleExists("http"), a.moduleExists("adaptive"), a.moduleExists("ts"), a.moduleExists("vmem"))
	d.update(func(s *vlcStartupStatus) { s.catalog = catalog })
}

func (d *vlcStartup) verifyMRL(a vlcStartupAPI, media uintptr, expected string) {
	if a.mrl == nil || a.free == nil {
		return
	}
	d.step("media-mrl-check")
	result := "different"
	if mrl := a.mrl(media); mrl != nil {
		if matchesVLCString(mrl, expected) {
			result = "match"
		}
		a.free(mrl)
	}
	d.update(func(s *vlcStartupStatus) { s.mrl = result })
}

func matchesVLCString(p *byte, expected string) bool {
	for i := range len(expected) {
		if *(*byte)(unsafe.Add(unsafe.Pointer(p), i)) != expected[i] {
			return false
		}
	}
	return *(*byte)(unsafe.Add(unsafe.Pointer(p), len(expected))) == 0
}

func (d *vlcStartup) verifyMedia(a vlcStartupAPI, player, media uintptr, release func(uintptr)) {
	if a.getMedia == nil {
		return
	}
	d.step("media-assignment-check")
	result := "different"
	if actual := a.getMedia(player); actual != 0 {
		if media == actual {
			result = "match"
		}
		release(actual)
	}
	d.update(func(s *vlcStartupStatus) { s.media = result })
}

func (d *vlcStartup) sample(a vlcStartupAPI, media uintptr, state int32) {
	d.update(func(s *vlcStartupStatus) {
		names := [...]string{"idle", "opening", "buffering", "playing", "paused", "stopped", "ended", "error"}
		s.state = "unknown"
		if state >= 0 && int(state) < len(names) {
			s.state = names[state]
		}
	})
	if a.getStats == nil {
		return
	}
	var stats vlcMediaStats
	if a.getStats(media, &stats) != 0 {
		d.update(func(s *vlcStartupStatus) {
			s.stats = "available"
			s.input = s.input || stats[0] > 0
			s.demux = s.demux || stats[2] > 0
			s.video = s.video || stats[6] > 0
		})
	}
}
