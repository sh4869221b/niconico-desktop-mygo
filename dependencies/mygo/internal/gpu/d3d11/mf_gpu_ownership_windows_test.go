//go:build windows && amd64 && mygo_mf_gpu_ownership

package d3d11

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/egoist/mygo/internal/gpu/d3d11/device"
	"github.com/egoist/mygo/internal/mfgpuownership"
)

const (
	canaryWidth        = 1920
	canaryHeight       = 1080
	canaryCopyResource = 47 // ID3D11DeviceContext::CopyResource
	queryPending       = 1
	doNotFlush         = 1
)

var (
	canaryResource  = guid{0x035f3ab4, 0x482e, 0x4e50, [8]byte{0xb4, 0x1f, 0x8a, 0x7f, 0x8b, 0xd8, 0x96, 0x0b}} // IDXGIResource
	canaryResource1 = guid{0x30961379, 0x4609, 0x4a41, [8]byte{0x99, 0x8e, 0x54, 0xfe, 0x56, 0x7e, 0xe0, 0xc1}} // IDXGIResource1
)

type canaryDevice struct{ dev, ctx, query uintptr }

func makeCanaryDevice() (canaryDevice, error) {
	dev, ctx, err := device.NewOnGPU()
	d := canaryDevice{dev: dev, ctx: ctx}
	if err != nil {
		return d, err
	}
	var desc [2]uint32 // D3D11_QUERY_EVENT, no flags
	if hr := call(d.dev, devCreateQuery, uintptr(unsafe.Pointer(&desc)), uintptr(unsafe.Pointer(&d.query))); hr != 0 || d.query == 0 {
		d.close()
		return d, fmt.Errorf("create GPU completion query: %#x", uint32(hr))
	}
	return d, nil
}

func (d *canaryDevice) close() {
	free(&d.query)
	free(&d.ctx)
	free(&d.dev)
}

func (d canaryDevice) submit() {
	call(d.ctx, ctxEnd, d.query)
	// This canary has offscreen native contexts and no swap chain to submit
	// work. The application render path must use its own normal submission.
	call(d.ctx, ctxFlush)
}

func (d canaryDevice) ready() (bool, error) {
	const getDeviceRemovedReason = 39
	var completed int32
	hr := call(d.ctx, ctxGetData, d.query, uintptr(unsafe.Pointer(&completed)), unsafe.Sizeof(completed), doNotFlush)
	if reason := call(d.dev, getDeviceRemovedReason); reason != 0 {
		return false, fmt.Errorf("D3D11 device removed: %#x", uint32(reason))
	}
	switch {
	case hr == 0 && completed != 0:
		return true, nil
	case hr == queryPending || hr == 0:
		return false, nil
	default:
		return false, fmt.Errorf("GPU completion query: %#x", uint32(hr))
	}
}

// Offscreen worker and the test controller use this bounded wait. A future
// UI integration must call ready once per pass and keep its current view.
func (d canaryDevice) await() error {
	end := time.Now().Add(2 * time.Second)
	for time.Now().Before(end) {
		if ok, err := d.ready(); ok || err != nil {
			return err
		}
		time.Sleep(time.Millisecond)
	}
	return errors.New("GPU completion timed out")
}

func (d canaryDevice) texture(w, h uint32, flags, misc, usage, access uint32) (uintptr, error) {
	desc := texture2DDesc{Width: w, Height: h, MipLevels: 1, ArraySize: 1,
		Format: formatB8G8R8A8Unorm, SampleCount: 1, Usage: usage, BindFlags: flags,
		CPUAccessFlags: access, MiscFlags: misc}
	var tex uintptr
	if hr := call(d.dev, devCreateTexture2D, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&tex))); hr != 0 || tex == 0 {
		free(&tex)
		return 0, fmt.Errorf("create GPU texture: %#x", uint32(hr))
	}
	return tex, nil
}

func canaryQI(obj uintptr, id guid) (uintptr, error) {
	var out uintptr
	if hr := call(obj, 0, uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(&out))); hr != 0 || out == 0 {
		free(&out)
		return 0, fmt.Errorf("GPU sharing interface: %#x", uint32(hr))
	}
	return out, nil
}

func canaryShare(tex uintptr, keyed bool) (uintptr, error) {
	var res, handle, hr uintptr
	var err error
	if keyed {
		res, err = canaryQI(tex, canaryResource1)
	} else {
		res, err = canaryQI(tex, canaryResource)
	}
	if err != nil {
		return 0, err
	}
	defer free(&res)
	if keyed {
		const createSharedHandle = 13
		hr = call(res, createSharedHandle, 0, 0x80000001, 0, uintptr(unsafe.Pointer(&handle)))
	} else {
		const getSharedHandle = 8
		hr = call(res, getSharedHandle, uintptr(unsafe.Pointer(&handle)))
	}
	if hr != 0 || handle == 0 {
		return 0, fmt.Errorf("GPU shared handle: %#x", uint32(hr))
	}
	return handle, nil
}

func (d canaryDevice) open(handle uintptr, keyed bool) (uintptr, error) {
	var out, hr uintptr
	if keyed {
		dev1, err := canaryQI(d.dev, iidID3D11Device1)
		if err != nil {
			return 0, err
		}
		defer free(&dev1)
		hr = call(dev1, devOpenSharedResource1, handle, uintptr(unsafe.Pointer(&iidID3D11Texture2D)), uintptr(unsafe.Pointer(&out)))
	} else {
		const openSharedResource = 28
		hr = call(d.dev, openSharedResource, handle, uintptr(unsafe.Pointer(&iidID3D11Texture2D)), uintptr(unsafe.Pointer(&out)))
	}
	if hr != 0 || out == 0 {
		free(&out)
		return 0, fmt.Errorf("open GPU texture on default hardware adapter: %#x", uint32(hr))
	}
	const getTexture2DDesc = 10
	var desc texture2DDesc
	call(out, getTexture2DDesc, uintptr(unsafe.Pointer(&desc)))
	if desc.Width != canaryWidth || desc.Height != canaryHeight || desc.Format != formatB8G8R8A8Unorm ||
		desc.SampleCount != 1 || desc.SampleQuality != 0 || desc.ArraySize != 1 || desc.MipLevels != 1 {
		free(&out)
		return 0, errors.New("imported GPU texture is incompatible with the copy destination")
	}
	return out, nil
}

type canaryCommand struct {
	color     [4]float32
	hold      time.Duration
	holding   chan struct{}
	completed chan error
}

type canaryStart struct {
	handles [mfgpuownership.Slots]uintptr
	err     error
}

func canaryProducer(q *mfgpuownership.Queue, start chan<- canaryStart, commands <-chan canaryCommand, stop <-chan struct{}) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	writer, err := makeCanaryDevice()
	if err != nil {
		start <- canaryStart{err: err}
		return
	}
	defer writer.close()
	bridge, err := makeCanaryDevice()
	if err != nil {
		start <- canaryStart{err: err}
		return
	}
	defer bridge.close()
	const keyedNT = 0x100 | 0x800
	source, err := writer.texture(canaryWidth, canaryHeight, bindRenderTarget|bindShaderResource, keyedNT, usageDefault, 0)
	if err != nil {
		start <- canaryStart{err: err}
		return
	}
	defer free(&source)
	var rtv uintptr
	if hr := call(writer.dev, devCreateRenderTargetView, source, 0, uintptr(unsafe.Pointer(&rtv))); hr != 0 || rtv == 0 {
		start <- canaryStart{err: fmt.Errorf("source GPU render target: %#x", uint32(hr))}
		return
	}
	defer free(&rtv)
	writerKey, err := canaryQI(source, iidIDXGIKeyedMutex)
	if err != nil {
		start <- canaryStart{err: err}
		return
	}
	defer free(&writerKey)
	nt, err := canaryShare(source, true)
	if err != nil {
		start <- canaryStart{err: err}
		return
	}
	copySource, openErr := bridge.open(nt, true)
	if err := syscall.CloseHandle(syscall.Handle(nt)); err != nil && openErr == nil {
		openErr = err
	}
	defer free(&copySource)
	if openErr != nil {
		start <- canaryStart{err: openErr}
		return
	}
	bridgeKey, err := canaryQI(copySource, iidIDXGIKeyedMutex)
	if err != nil {
		start <- canaryStart{err: err}
		return
	}
	defer free(&bridgeKey)

	const sharedLegacy = 2
	var intermediate [mfgpuownership.Slots]uintptr
	var setup canaryStart
	for i := range intermediate {
		intermediate[i], setup.err = bridge.texture(canaryWidth, canaryHeight, bindShaderResource, sharedLegacy, usageDefault, 0)
		defer free(&intermediate[i])
		if setup.err == nil {
			setup.handles[i], setup.err = canaryShare(intermediate[i], false)
		}
		if setup.err != nil {
			start <- setup
			return
		}
	}
	// Keep all creator COM references until the reader has finished and
	// the controller stops the producer. Legacy handles are not closed.
	start <- setup
	for {
		select {
		case <-stop:
			return
		case cmd := <-commands:
			id, ok := q.BeginWrite()
			if !ok {
				cmd.completed <- errors.New("no writable diagnostic slot")
				continue
			}
			err := canaryWrite(cmd, stop, writer, bridge, rtv, writerKey, bridgeKey, copySource, intermediate[id.Slot])
			if err != nil {
				q.Fail()
			} else {
				q.Written(id)
			}
			cmd.completed <- err
			if err != nil {
				<-stop // quarantine both devices until the reader has torn down
				return
			}
		}
	}
}

func canaryWrite(cmd canaryCommand, stop <-chan struct{}, writer, bridge canaryDevice, rtv, writerKey, bridgeKey, source, dest uintptr) error {
	if hr := call(writerKey, keyedAcquireSync, 0, 100); hr != 0 {
		return fmt.Errorf("acquire writer key 0: %#x", uint32(hr))
	}
	call(writer.ctx, ctxClearRenderTargetView, rtv, uintptr(unsafe.Pointer(&cmd.color)))
	writer.submit()
	if err := writer.await(); err != nil {
		return err // quarantine this device and source without reusing the slot
	}
	if cmd.hold != 0 {
		close(cmd.holding)
		timer := time.NewTimer(cmd.hold)
		defer timer.Stop()
		select {
		case <-stop:
		case <-timer.C:
		}
	}
	if hr := call(writerKey, keyedReleaseSync, 1); hr != 0 {
		return fmt.Errorf("release writer key 1: %#x", uint32(hr))
	}
	if hr := call(bridgeKey, keyedAcquireSync, 1, 100); hr != 0 {
		return fmt.Errorf("acquire bridge key 1: %#x", uint32(hr))
	}
	call(bridge.ctx, canaryCopyResource, dest, source)
	bridge.submit()
	if err := bridge.await(); err != nil {
		return err
	}
	if hr := call(bridgeKey, keyedReleaseSync, 0); hr != 0 {
		return fmt.Errorf("release bridge key 0: %#x", uint32(hr))
	}
	return nil
}

// Probe one generated corner pixel after the queue and both copies have
// completed. Validation only: the transfer and private selection use no CPU pixels.
func (d canaryDevice) marker(tex uintptr) ([4]byte, error) {
	const staging, cpuRead, mapRead, doNotWait = 3, 0x20000, 1, 0x100000
	check, err := d.texture(1, 1, 0, 0, staging, cpuRead)
	if err != nil {
		return [4]byte{}, err
	}
	defer free(&check)
	box := [6]uint32{0, 0, 0, 1, 1, 1}
	call(d.ctx, ctxCopySubresourceRegion, check, 0, 0, 0, 0, tex, 0, uintptr(unsafe.Pointer(&box)))
	d.submit()
	if err := d.await(); err != nil {
		return [4]byte{}, err
	}
	var mapped struct {
		data            uintptr
		rowPitch, depth uint32
	}
	if hr := call(d.ctx, ctxMap, check, 0, mapRead, doNotWait, uintptr(unsafe.Pointer(&mapped))); hr != 0 {
		return [4]byte{}, fmt.Errorf("read generated corner marker: %#x", uint32(hr))
	}
	defer call(d.ctx, ctxUnmap, check, 0)
	if mapped.data == 0 || mapped.rowPitch < 4 {
		return [4]byte{}, errors.New("invalid mapping for the generated corner marker")
	}
	return *(*[4]byte)(ptr(mapped.data)), nil
}

func TestMFGPUOwnershipCanary(t *testing.T) {
	if os.Getenv("MYGO_MF_GPU_OWNERSHIP") != "1" {
		t.Skip("opt in with MYGO_MF_GPU_OWNERSHIP=1 on an approved Windows GPU")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var q mfgpuownership.Queue
	start, stop := make(chan canaryStart, 1), make(chan struct{})
	commands, done := make(chan canaryCommand, 1), make(chan struct{})
	go func() {
		defer close(done)
		canaryProducer(&q, start, commands, stop)
	}()
	defer func() {
		q.Close()
		close(stop)
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("producer did not terminate; its device was not freed from another thread")
		}
	}()
	var startup canaryStart
	select {
	case startup = <-start:
	case <-time.After(5 * time.Second):
		t.Fatal("producer device initialization did not complete")
	}
	if startup.err != nil {
		t.Fatal(startup.err)
	}
	renderer, err := makeCanaryDevice()
	if err != nil {
		t.Fatal(err)
	}
	defer renderer.close()
	var shared [mfgpuownership.Slots]uintptr
	for i, handle := range startup.handles {
		shared[i], err = renderer.open(handle, false)
		if err != nil {
			t.Fatal(err)
		}
		defer free(&shared[i])
	}
	var private [2]uintptr
	for i := range private {
		private[i], err = renderer.texture(canaryWidth, canaryHeight, bindShaderResource, 0, usageDefault, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer free(&private[i])
	}
	write := func(color [4]float32, hold time.Duration) canaryCommand {
		cmd := canaryCommand{color: color, hold: hold, holding: make(chan struct{}), completed: make(chan error, 1)}
		commands <- cmd
		return cmd
	}
	await := func(cmd canaryCommand) {
		t.Helper()
		select {
		case err := <-cmd.completed:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("producer copy did not complete")
		}
	}
	holding := func(cmd canaryCommand) {
		t.Helper()
		select {
		case <-cmd.holding:
		case err := <-cmd.completed:
			t.Fatalf("worker left before entering hold: %v", err)
		case <-time.After(3 * time.Second):
			t.Fatal("writer hold not armed")
		}
	}
	check := func(tex uintptr, color [4]byte) {
		t.Helper()
		if marker, err := renderer.marker(tex); err != nil || marker != color {
			t.Fatalf("generated BGRA marker %v, expected %v: %v", marker, color, err)
		}
	}
	shown := 1
	adopt := func() {
		t.Helper()
		old := q.Visible()
		id, ok := q.BeginRead()
		if !ok {
			t.Fatal("no completed producer frame to copy")
		}
		next := 1 - shown
		call(renderer.ctx, canaryCopyResource, private[next], shared[id.Slot])
		renderer.submit()
		if q.Visible() != old {
			t.Fatal("copy submission prematurely changed the visible ticket")
		}
		if err := renderer.await(); err != nil {
			q.Fail()
			t.Fatal(err)
		}
		if !q.Read(id) {
			t.Fatal("completion was not admitted")
		}
		shown = next
	}
	red := [4]float32{1, 0, 0, 1}
	green := [4]float32{0, 1, 0, 1}
	await(write(red, 0))
	adopt()
	check(private[shown], [4]byte{0, 0, 255, 255})
	old := q.Visible()
	held := write(green, 200*time.Millisecond)
	holding(held)
	for i := 0; i < 4; i++ {
		if q.Visible() != old {
			t.Fatal("the writer changed the retained image")
		}
		if _, ok := q.BeginRead(); ok {
			t.Fatal("an uncompleted producer write was readable")
		}
		time.Sleep(15 * time.Millisecond)
	}
	await(held)
	adopt()
	check(private[shown], [4]byte{0, 255, 0, 255})
	stale := write(red, 200*time.Millisecond)
	holding(stale)
	q.Seek()
	await(stale)
	if _, ok := q.BeginRead(); ok || q.Visible().Serial != 0 || !q.Drained() {
		t.Fatal("late producer work crossed the generation boundary")
	}
	await(write(red, 0))
	read, ok := q.BeginRead()
	if !ok {
		t.Fatal("no producer slot for a seek during renderer copy")
	}
	call(renderer.ctx, canaryCopyResource, private[1-shown], shared[read.Slot])
	renderer.submit()
	q.Seek()
	if q.Drained() {
		t.Fatal("seek reclaimed the in-flight renderer read")
	}
	if err := renderer.await(); err != nil {
		q.Fail()
		t.Fatal(err)
	}
	if q.Read(read) || !q.Drained() || q.Visible().Serial != 0 {
		t.Fatal("a late renderer completion crossed the generation boundary")
	}
	await(write(red, 0))
	adopt()
	check(private[shown], [4]byte{0, 0, 255, 255})
	closing := write(green, 200*time.Millisecond)
	holding(closing)
	q.Close()
	if q.Drained() {
		t.Fatal("closing retired a slot before producer GPU completion")
	}
	await(closing)
	if !q.Drained() || q.Visible().Serial != 0 {
		t.Fatal("closing did not drain the completed stale write")
	}
	t.Log("hardware sharing, both query boundaries, generated markers, hold, seek and close passed")
}
