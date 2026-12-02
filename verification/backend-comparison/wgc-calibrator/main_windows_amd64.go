package main

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"runtime"
	"time"
)

func main() {
	fps := flag.Int("fps", 60, "synthetic counter cadence (30 or 60)")
	flag.Parse()
	if flag.NArg() != 0 || (*fps != 30 && *fps != 60) {
		fmt.Fprintln(os.Stderr, "usage: wgc-calibrator [-fps 30|60]")
		os.Exit(2)
	}
	result := calibrate(*fps)
	if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
		fmt.Fprintln(os.Stderr, "write synthetic ledger:", err)
		os.Exit(1)
	}
	if result.Normal != "matched-self-window-normal-only" {
		os.Exit(2)
	}
}

func calibrate(fps int) (r report) {
	r = report{
		Schema: "synthetic-own-window-wgc-boundaries-v1",
		FPS:    fps, Plan: make([]int, markerCount),
		Scope: map[string]bool{
			"own_synthetic_window_only": true, "same_run_window_and_fixture_verified": false,
			"planned_ids_verified": true, "producer_closed_no_record_loss": false,
			"capture_closed_and_drained_no_record_loss":             false,
			"stage_and_same_acquisition_marker_provenance_verified": true,
		},
		Producer: make([]produced, 0, markerCount), Frames: []acquisition{},
	}
	for id := range r.Plan {
		r.Plan[id] = id
	}
	var err error
	var finalCaptureHz int64
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer func() {
		if err != nil {
			r.Failure = err.Error()
		}
		r.finishClock(readCounter(frequencyProc), finalCaptureHz)
		r.judgeNormal()
	}()

	for _, proc := range []struct {
		name string
		find func() error
	}{
		{"Windows process DPI API", setDPIContext.Find},
		{"WinRT activation", getFactory.Find},
		{"D3D11CreateDevice", createDevice.Find},
		{"D3D11 WinRT device wrapper", wrapDevice.Find},
	} {
		if proc.find() != nil {
			err = fmt.Errorf("%s unavailable", proc.name)
			return
		}
	}
	r.ProducerHz = readCounter(frequencyProc)
	if r.ProducerHz <= 0 {
		err = errors.New("producer QPC frequency unavailable")
		return
	}
	var runTag [2]byte
	if _, err = rand.Read(runTag[:]); err != nil {
		return
	}
	nonce := binary.LittleEndian.Uint16(runTag[:])
	hwnd, err := calibrationWindow()
	if err != nil {
		return
	}
	defer func() {
		if live, _, _ := isWindow.Call(hwnd); live == 0 {
			return
		}
		closed, _, e := destroyWindow.Call(hwnd)
		if closed == 0 {
			err = errors.Join(err, fmt.Errorf("close fixture window: %w", e))
			r.Scope["same_run_window_and_fixture_verified"] = false
		}
	}()
	p, err := makeProducer(hwnd)
	if err != nil {
		return
	}
	defer p.close()

	pixels := make([]uint32, width*height)
	paint(pixels, bootstrap, nonce)
	p.submit(pixels, 0)
	if a := p.present(); a.HRESULT != 0 {
		err = fmt.Errorf("bootstrap Present: HRESULT 0x%08x", a.HRESULT)
		return
	}
	if err = until(hwnd, time.Now().Add(100*time.Millisecond)); err != nil {
		return
	}

	events := make([]uintptr, markerCount)
	for i := range events {
		// A device can decline optional GPU completion queries. The other
		// boundaries are still valid, and the GPU field remains absent.
		if events[i], err = p.event(); err != nil {
			events[i] = 0
			err = nil
		}
		defer release(events[i])
	}

	ready, stop := make(chan struct{}), make(chan struct{})
	done := make(chan captureResult, 1)
	go func() { done <- runCapture(hwnd, nonce, ready, stop) }()
	var observed captureResult
	select {
	case <-ready:
		r.Attempted = true
	case observed = <-done:
		err = observed.err
		return
	case <-time.After(5 * time.Second):
		close(stop)
		err = errors.New("capture startup timed out")
		return
	}
	// A tagged bootstrap surface is allowed before generation. Leave time
	// for the session to start delivering its own-window frames.
	if err = until(hwnd, time.Now().Add(180*time.Millisecond)); err == nil {
		err = produce(hwnd, p, &r, pixels, events, nonce)
	}
	close(stop)
	select {
	case observed = <-done:
	case <-time.After(3 * time.Second):
		err = errors.Join(err, errors.New("capture shutdown timed out"))
		return
	}
	err = errors.Join(err, observed.err)
	r.Attempted, r.CaptureHz, finalCaptureHz = observed.started, observed.startHz, observed.endHz
	if observed.frames != nil {
		r.Frames = observed.frames
	}
	r.Scope["capture_closed_and_drained_no_record_loss"] = observed.drained
	r.Scope["same_run_window_and_fixture_verified"] = pump(hwnd) && observed.started
	return
}

func until(hwnd uintptr, deadline time.Time) error {
	for {
		if !pump(hwnd) {
			return errors.New("fixture window closed, hidden or changed extent")
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil
		}
		time.Sleep(min(remaining, 2*time.Millisecond))
	}
}

func produce(hwnd uintptr, p producer, r *report, pixels []uint32, events []uintptr, nonce uint16) error {
	firstPending := 0
	observeGPU := func() {
		for firstPending < len(r.Producer) {
			event := events[firstPending]
			if event != 0 {
				if !p.finished(event) {
					return
				}
				r.Producer[firstPending].GPU = tick()
			}
			firstPending++
		}
	}
	start := time.Now()
	for id := range r.Plan {
		if err := until(hwnd, start.Add(time.Duration(id)*time.Second/time.Duration(r.FPS))); err != nil {
			return err
		}
		paint(pixels, id, nonce)
		row := produced{ID: id, Generated: tick()}
		row.Submitted = p.submit(pixels, events[id])
		a := p.present()
		row.Present = []attempt{a}
		r.Producer = append(r.Producer, row)
		if err := hr("synthetic Present", a.HRESULT); err != nil {
			return err
		}
		observeGPU()
	}
	if err := until(hwnd, time.Now().Add(400*time.Millisecond)); err != nil {
		return err
	}
	observeGPU()
	r.Scope["producer_closed_no_record_loss"] = true
	return nil
}
