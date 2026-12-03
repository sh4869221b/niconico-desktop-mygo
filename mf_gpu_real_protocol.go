//go:build mygo_mfgpudiag

package main

import (
	"errors"
	"path/filepath"
	"strings"
	"time"
)

const mfGPURealFlag = "--diagnostic-mf-gpu-play"
const mfGPURealVideo = "so41178183"

type mfGPURealOptions struct {
	mode, phase, receipt string
}

func parseMFGPUReal(args []string) (mfGPURealOptions, error) {
	for _, arg := range args {
		if arg != mfGPURealFlag && !strings.HasPrefix(arg, mfGPURealFlag+"=") {
			continue
		}
		if len(args) == 4 && args[0] == mfGPURealFlag &&
			(args[1] == "baseline" || args[1] == "gpu") &&
			(args[2] == "short" || args[2] == "warm") && mfGPURealLocalPath(args[3]) {
			return mfGPURealOptions{args[1], args[2], args[3]}, nil
		}
		return mfGPURealOptions{}, errors.New("usage: --diagnostic-mf-gpu-play baseline|gpu short|warm <new absolute drive path ending in .json>")
	}
	return mfGPURealOptions{}, nil
}

func mfGPURealLocalPath(path string) bool {
	if len(path) < 9 || path[1] != ':' || path[2] != '\\' ||
		!(path[0] >= 'A' && path[0] <= 'Z' || path[0] >= 'a' && path[0] <= 'z') ||
		!strings.EqualFold(filepath.Ext(path), ".json") || strings.ContainsAny(path[2:], "\x00\r\n\t:/\"<>|*?") {
		return false
	}
	for _, part := range strings.Split(path[3:], "\\") {
		if strings.TrimRight(part, " .") != part || part == "" {
			return false
		}
	}
	return true
}

func (o mfGPURealOptions) interval() (start, end time.Duration) {
	if o.phase == "short" {
		return 8 * time.Second, 28 * time.Second
	}
	return 2 * time.Minute, 12 * time.Minute
}

type mfGPURealProgress struct {
	requested, attempted, opened bool
	from, to, last               time.Duration
	sawClock, measuring          bool
}

func (p *mfGPURealProgress) request() bool {
	if p.requested {
		return false
	}
	p.requested = true
	return true
}

func (p *mfGPURealProgress) attempt(eligible bool) bool {
	if p.attempted || !p.requested || !eligible {
		return false
	}
	p.attempted = true
	return true
}

func (p *mfGPURealProgress) open(eligible bool) bool {
	if !p.attempted || p.opened || !eligible {
		return false
	}
	p.opened = true
	return true
}

func mfGPURealRaster(width, height int) bool { return width == 1920 && height == 1080 }

func (p *mfGPURealProgress) clock(at time.Duration, matched bool) (start, end bool, reason string) {
	if p.sawClock && at < p.last {
		return false, false, "clock-rewound"
	}
	p.sawClock, p.last = true, at
	if !p.measuring && at >= p.from {
		if !matched || at > p.from+time.Second {
			return false, false, "warm-start-unverified"
		}
		p.measuring = true
		return true, false, ""
	}
	if p.measuring && at >= p.to {
		if at > p.to+time.Second {
			return false, false, "warm-end-unverified"
		}
		return false, true, ""
	}
	return false, false, ""
}
