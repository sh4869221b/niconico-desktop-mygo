//go:build mygo_measure58

package main

import (
	"context"
	"math"
	"syscall"
	"time"
	"unsafe"

	"github.com/sh4869221b/niconico-mygo-shared/mygo"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

var (
	measure58User32       = syscall.NewLazyDLL("user32.dll")
	measure58FindSurface  = measure58User32.NewProc("FindWindowExW")
	measure58WindowDPI    = measure58User32.NewProc("GetDpiForWindow")
	measure58SendMouse    = measure58User32.NewProc("SendMessageW")
	measure58MouseCapture = measure58User32.NewProc("GetCapture")
)

type seekTrack58 struct {
	bounds ui.Rect
	inset  float32
	rtl    bool
}

var measure58Track seekTrack58

func traceSeekSlider58(c *ui.Context, slider ui.Element) {
	if seek58Log != nil {
		// Slider's content begins half a knob width inside its outer box.
		measure58Track = seekTrack58{slider.Bounds(), c.Theme().Space(5) / 2, c.Direction() == ui.RightToLeft}
	}
}

func sendPointer58(surface uintptr, kind string, point uintptr) {
	const (
		mouseMove  = 0x0200
		buttonDown = 0x0201
		buttonUp   = 0x0202
		leftHeld   = 1
	)
	message, held := uintptr(mouseMove), uintptr(leftHeld)
	switch kind {
	case "down":
		message = buttonDown
	case "up":
		message, held = buttonUp, 0
	}
	measure58SendMouse.Call(surface, message, held, point)
}

// replaySeekPointer58 targets only the native surface of the benchmark's own
// window. It uses the normal Windows mouse handler and never moves the cursor.
// onEvent runs on the UI thread; nil is used for failed or interrupted input.
func replaySeekPointer58(ctx context.Context, win *mygo.Window, mode string, start, target, duration time.Duration, onEvent func(event *seekPointerEvent58, at time.Time, reason string)) {
	root := win.NativeHandle()
	if root == 0 {
		onEvent(nil, time.Now(), "measurement window unavailable")
		return
	}
	class, _ := syscall.UTF16PtrFromString("MyGoSurface")
	surface, _, _ := measure58FindSurface.Call(root, 0, uintptr(unsafe.Pointer(class)), 0)
	dpi, _, _ := measure58WindowDPI.Call(root)
	if surface == 0 || dpi == 0 {
		onEvent(nil, time.Now(), "measurement surface unavailable")
		return
	}
	scale := float64(dpi) / 96
	events := seekPointerEvents58(mode, start, target)
	go func() {
		var pressedAt, lastAt time.Time
		var lastPoint uintptr
		for _, event := range events {
			expected := pressedAt.Add(event.after)
			if !pressedAt.IsZero() {
				timer := time.NewTimer(time.Until(expected))
				select {
				case <-ctx.Done():
					timer.Stop()
					return
				case <-timer.C:
				}
			}
			var delivered bool
			mygo.RunOnMain(func() {
				if ctx.Err() != nil {
					return // window closing
				}
				now := time.Now()
				capture, _, _ := measure58MouseCapture.Call()
				abort := func(reason string) {
					if !pressedAt.IsZero() && capture == surface {
						sendPointer58(surface, "up", lastPoint)
					}
					onEvent(nil, now, reason)
				}
				if !win.IsFocused() || pressedAt.IsZero() && capture != 0 || !pressedAt.IsZero() && capture != surface {
					abort("measurement window lost focus or pointer capture")
					return
				}
				if !pressedAt.IsZero() && (now.Sub(expected) > pointerInterval58 || now.Sub(lastAt) < pointerInterval58/2) {
					abort("Windows did not service this pointer event within the replay cadence")
					return
				}
				track := measure58Track
				if track.bounds.W <= 2*track.inset || track.bounds.H <= 0 {
					abort("seek slider was not laid out")
					return
				}
				x, y := seekPointerPosition58(track.bounds, track.inset, track.rtl, event.position, duration)
				px, py := int(math.Round(float64(x)*scale)), int(math.Round(float64(y)*scale))
				if px < 0 || px > math.MaxInt16 || py < 0 || py > math.MaxInt16 {
					abort("seek slider lies outside the measurement surface coordinates")
					return
				}
				if pressedAt.IsZero() {
					pressedAt = now
				}
				lastAt, lastPoint = now, uintptr(px)|uintptr(py)<<16
				sendPointer58(surface, event.kind, lastPoint)
				onEvent(&event, now, "") // record dispatch start; the title changes after release
				delivered = true
			})
			if !delivered {
				return
			}
		}
	}()
}
