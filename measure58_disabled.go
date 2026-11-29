//go:build !mygo_measure58 || !windows

package main

import (
	"time"

	"github.com/egoist/mygo/ui"
)

func traceSeek58(time.Duration, string) {}

func traceNativeFailure58(string) {}

func traceSeekSlider58(*ui.Context, ui.Element) {}
