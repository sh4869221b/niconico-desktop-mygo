package main

import (
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

var (
	roInit           = combase.NewProc("RoInitialize")
	roUninit         = combase.NewProc("RoUninitialize")
	getFactory       = combase.NewProc("RoGetActivationFactory")
	makeString       = combase.NewProc("WindowsCreateString")
	deleteString     = combase.NewProc("WindowsDeleteString")
	wrapDevice       = d3d.NewProc("CreateDirect3D11DeviceFromDXGIDevice")
	iidWindowInterop = guid(0x3628e81b, 0x3cac, 0x4c60, 0xb7f423ce0e0c3356)
	iidItem          = guid(0x79c3f95b, 0x31f7, 0x4ec2, 0xa464632ef5d30760)
	iidPoolStatics2  = guid(0x589b103f, 0x6bbc, 0x5df5, 0xa99102e28b3b66d5)
	iidSurfaceAccess = guid(0xa9b3d012, 0x3df2, 0x4ee3, 0xb8d18695f457d3c1)
	iidSession2      = guid(0x2c39ae40, 0x7d2e, 0x5044, 0x804e8b6799d4cf9e)
	iidMultithread   = guid(0x9b7e4e00, 0x342c, 0x4106, 0xa19f4f2704f689f0)
)

const captureLimit = 1024

type size struct{ Width, Height int32 }

func factory(class string, iid *syscall.GUID) (uintptr, error) {
	classUTF16, _ := syscall.UTF16FromString(class)
	var name, ptr uintptr
	code, _, _ := makeString.Call(uintptr(unsafe.Pointer(&classUTF16[0])), uintptr(len(classUTF16)-1), uintptr(unsafe.Pointer(&name)))
	if err := hr("WindowsCreateString", uint32(code)); err != nil {
		return 0, err
	}
	defer deleteString.Call(name)
	code, _, _ = getFactory.Call(name, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&ptr)))
	return ptr, hr(class+" activation", uint32(code))
}

func windowItem(window uintptr) (uintptr, error) {
	interop, err := factory("Windows.Graphics.Capture.GraphicsCaptureItem", &iidWindowInterop)
	if err != nil {
		return 0, err
	}
	defer release(interop)
	var item uintptr
	if err := hr("CreateForWindow", vcall(interop, 3, window,
		uintptr(unsafe.Pointer(&iidItem)), uintptr(unsafe.Pointer(&item)))); err != nil {
		return 0, err
	}
	var content size
	err = hr("capture item size", vcall(item, 7, uintptr(unsafe.Pointer(&content))))
	if err == nil && content != (size{width, height}) {
		err = fmt.Errorf("own-window extent differs from fixture (%dx%d)", content.Width, content.Height)
	}
	if err != nil {
		release(item)
		return 0, err
	}
	return item, nil
}

func captureDevice() (device, ctx, winrt uintptr, err error) {
	if device, ctx, err = hardwareDevice("capture"); err != nil {
		return
	}
	defer func() {
		if err != nil {
			release(ctx)
			release(device)
		}
	}()
	mt, err := query("ID3D11Multithread", ctx, &iidMultithread)
	if err != nil {
		return
	}
	vcall(mt, 5, 1) // SetMultithreadProtected(TRUE)
	protected := vcall(mt, 6)
	release(mt)
	if protected == 0 {
		err = errors.New("capture D3D context multithread protection unavailable")
		return
	}
	dxgi, err := query("IDXGIDevice", device, &iidDXGIDevice)
	if err != nil {
		return
	}
	defer release(dxgi)
	code, _, _ := wrapDevice.Call(dxgi, uintptr(unsafe.Pointer(&winrt)))
	err = hr("CreateDirect3D11DeviceFromDXGIDevice", uint32(code))
	return
}

func framePool(device uintptr) (uintptr, error) {
	statics, err := factory("Windows.Graphics.Capture.Direct3D11CaptureFramePool", &iidPoolStatics2)
	if err != nil {
		return 0, err
	}
	defer release(statics)
	var pool uintptr
	extent := uintptr(width) | uintptr(height)<<32 // SizeInt32 by value on x64
	code := vcall(statics, 6, device, bgra8, 4, extent, uintptr(unsafe.Pointer(&pool)))
	return pool, hr("CreateFreeThreaded", code)
}

func startSession(pool, item uintptr) (uintptr, error) {
	var session uintptr
	if err := hr("CreateCaptureSession", vcall(pool, 10, item, uintptr(unsafe.Pointer(&session)))); err != nil {
		return 0, err
	}
	err := setCursorOff(session)
	if err == nil {
		err = hr("StartCapture", vcall(session, 6))
	}
	if err != nil {
		closeObject("close failed capture session", session)
		release(session)
		return 0, err
	}
	return session, nil
}

func setCursorOff(session uintptr) error {
	control, err := query("IGraphicsCaptureSession2", session, &iidSession2)
	if err != nil {
		return err
	}
	defer release(control)
	if err := hr("disable captured cursor", vcall(control, 7, 0)); err != nil {
		return err
	}
	enabled := uint8(1)
	if err := hr("verify captured cursor disabled", vcall(control, 6, uintptr(unsafe.Pointer(&enabled)))); err != nil {
		return err
	}
	if enabled != 0 {
		return errors.New("cursor capture still enabled")
	}
	return nil
}

type stagingSlot struct {
	texture uintptr
	record  *acquisition
}

type captureResult struct {
	frames           []acquisition
	startHz, endHz   int64
	started, drained bool
	err              error
}

// The only capture input is the handle returned by calibrationWindow.
// The worker owns its WinRT apartment, D3D context and staging ring.
func runCapture(window uintptr, nonce uint16, ready chan<- struct{}, stop <-chan struct{}) (out captureResult) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	code, _, _ := roInit.Call(1) // RO_INIT_MULTITHREADED
	if out.err = hr("RoInitialize", uint32(code)); out.err != nil {
		return
	}
	defer roUninit.Call()
	out.startHz = readCounter(frequencyProc)
	item, err := windowItem(window)
	if err != nil {
		out.err = err
		return
	}
	defer release(item)
	device, ctx, wrapped, err := captureDevice()
	if err != nil {
		out.err = err
		return
	}
	defer release(device)
	defer release(ctx)
	defer release(wrapped)
	pool, err := framePool(wrapped)
	if err != nil {
		out.err = err
		return
	}
	defer release(pool)
	defer func() {
		out.err = errors.Join(out.err, closeObject("close frame pool", pool))
		out.drained = out.drained && out.err == nil
	}()
	var slots [8]stagingSlot
	for i := range slots {
		// D3D11_TEXTURE2D_DESC with STAGING + CPU_ACCESS_READ.
		desc := [11]uint32{cropWidth, cropHeight, 1, 1, bgra8, 1, 0, 3, 0, 0x20000, 0}
		err := hr("create staging crop", vcall(device, deviceCreateTexture2D, uintptr(unsafe.Pointer(&desc)),
			0, uintptr(unsafe.Pointer(&slots[i].texture))))
		if err != nil {
			out.err = err
			return
		}
		defer release(slots[i].texture)
	}
	session, err := startSession(pool, item)
	if err != nil {
		out.err = err
		return
	}
	defer release(session)
	defer func() { out.err = errors.Join(out.err, closeObject("close capture session", session)) }()
	out.started = true
	close(ready)
	out.frames, out.drained, out.err = pollFrames(pool, ctx, slots[:], nonce, stop)
	out.endHz = readCounter(frequencyProc)
	return
}

func pollFrames(pool, ctx uintptr, slots []stagingSlot, nonce uint16, stop <-chan struct{}) ([]acquisition, bool, error) {
	// Reserve the entire ledger so staging records never point into a slice
	// that moves. Exhaustion is recorded as an incomplete trial.
	frames := make([]acquisition, 0, captureLimit)
	var drainDeadline time.Time
	for {
		select {
		case <-stop:
			if drainDeadline.IsZero() {
				drainDeadline = time.Now().Add(250 * time.Millisecond)
			}
		default:
		}
		copied, acquiredAny := false, false
		for i := 0; i < 8; i++ {
			var frame uintptr
			if err := hr("TryGetNextFrame", vcall(pool, 7, uintptr(unsafe.Pointer(&frame)))); err != nil {
				return frames, false, err
			}
			if frame == 0 {
				break
			}
			acquiredAny = true
			acquired := tick()
			if len(frames) == cap(frames) {
				return frames, false, errors.Join(errors.New("synthetic acquisition ledger full"), returnFrame(frame, nil))
			}
			frames = append(frames, acquisition{Seq: len(frames) + 1, Acquired: acquired, Outcome: "readback-dropped"})
			a := &frames[len(frames)-1]
			slot := freeSlot(slots)
			copyErr := copyCrop(frame, ctx, slot, a)
			returnErr := returnFrame(frame, a)
			if err := errors.Join(copyErr, returnErr); err != nil {
				return frames, false, err
			}
			copied = copied || slot != nil
		}
		if copied {
			// The capture context has no Present to submit its command
			// buffer. Flush once per copy batch, after returning frames.
			vcall(ctx, contextFlush)
		}
		pending, err := decodeReady(ctx, slots, nonce)
		if err != nil {
			return frames, false, err
		}
		if !drainDeadline.IsZero() && time.Now().After(drainDeadline) {
			if pending != 0 {
				return frames, false, errors.New("timed out draining staging readback")
			}
			if !acquiredAny {
				return frames, true, nil
			}
			return frames, false, errors.New("capture queue did not drain")
		}
		time.Sleep(time.Millisecond)
	}
}

func freeSlot(slots []stagingSlot) *stagingSlot {
	for i := range slots {
		if slots[i].record == nil {
			return &slots[i]
		}
	}
	return nil
}

func copyCrop(frame, ctx uintptr, slot *stagingSlot, a *acquisition) error {
	if err := hr("WGC SystemRelativeTime", vcall(frame, 7, uintptr(unsafe.Pointer(&a.RawTime)))); err != nil {
		return err
	}
	var content size
	if err := hr("WGC ContentSize", vcall(frame, 8, uintptr(unsafe.Pointer(&content)))); err != nil {
		return err
	}
	if content != (size{width, height}) {
		return fmt.Errorf("capture frame extent changed (%dx%d)", content.Width, content.Height)
	}
	if slot == nil {
		return nil // Preserve the unassigned dropped readback record.
	}
	var surface, texture uintptr
	if err := hr("WGC Surface", vcall(frame, 6, uintptr(unsafe.Pointer(&surface)))); err != nil {
		return err
	}
	defer release(surface)
	access, err := query("IDirect3DDxgiInterfaceAccess", surface, &iidSurfaceAccess)
	if err != nil {
		return err
	}
	defer release(access)
	if err := hr("WGC texture", vcall(access, 3, uintptr(unsafe.Pointer(&iidTexture)),
		uintptr(unsafe.Pointer(&texture)))); err != nil {
		return err
	}
	defer release(texture)
	// D3D11_BOX (right, bottom, back are exclusive). Only the two
	// synthetic marker rows are copied; no captured pixels leave RAM.
	region := [6]uint32{cropX, cropY, 0, cropX + cropWidth, cropY + cropHeight, 1}
	vcall(ctx, contextCopyRegion, slot.texture, 0, 0, 0, 0, texture, 0, uintptr(unsafe.Pointer(&region)))
	slot.record = a
	return nil
}

func returnFrame(frame uintptr, a *acquisition) error {
	err := closeObject("return WGC frame", frame)
	release(frame)
	if a != nil {
		a.Released = tick()
	}
	return err
}

func decodeReady(ctx uintptr, slots []stagingSlot, nonce uint16) (int, error) {
	pending := 0
	for i := range slots {
		slot := &slots[i]
		a := slot.record
		if a == nil {
			continue
		}
		var mapped struct {
			Data       unsafe.Pointer
			Row, Depth uint32
		}
		if a.Readback == 0 {
			a.Readback = tick()
		}
		code := vcall(ctx, contextMap, slot.texture, 0, 1, 0x100000, uintptr(unsafe.Pointer(&mapped)))
		if code == wasStillDrawing {
			pending++
			continue
		}
		if err := hr("Map synthetic crop", code); err != nil {
			return pending, err
		}
		if mapped.Data == nil || mapped.Row < cropWidth*4 || mapped.Row > 1<<20 {
			vcall(ctx, contextUnmap, slot.texture, 0)
			return pending, errors.New("invalid staging crop mapping")
		}
		a.Decode = tick()
		a.classify(unsafe.Slice((*byte)(mapped.Data), int(mapped.Row)*cropHeight), int(mapped.Row), nonce)
		vcall(ctx, contextUnmap, slot.texture, 0)
		slot.record = nil
	}
	return pending, nil
}
