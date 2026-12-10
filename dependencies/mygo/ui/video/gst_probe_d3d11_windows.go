//go:build windows && amd64 && mygo_gstreamer_probe

package video

import (
	"errors"
	"fmt"
	"runtime"
	"slices"
	"sync"
	"syscall"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/egoist/mygo/internal/gpu/d3d11/device"
	"github.com/egoist/mygo/internal/scene"
)

const probeD3D11Memory = "memory:D3D11Memory"

var (
	gstD3D11Once          sync.Once
	gstD3D11Err           error
	gstD3D11New           func(int64, uint32) uintptr
	gstD3D11DeviceHandle  func(uintptr) uintptr
	gstD3D11ContextHandle func(uintptr) uintptr
	gstD3D11ContextNew    func(uintptr) uintptr
	gstD3D11Lock          func(uintptr)
	gstD3D11Unlock        func(uintptr)
	gstIsD3D11Memory      func(uintptr) int32
	gstD3D11Resource      func(uintptr) uintptr
	gstD3D11TextureDesc   func(uintptr, *texture2DDesc) int32
	gstD3D11Subresource   func(uintptr) uint32
	gstProbeParseBin      func(string, int32, *uintptr) uintptr
	gstProbeBinGetByName  func(uintptr, string) uintptr
	gstProbeSetContext    func(uintptr, uintptr)
	gstProbeRefSink       func(uintptr) uintptr
	gstProbeBufferMemory  func(uintptr, uint32) uintptr
	gstProbeMemoryCount   func(uintptr) uint32
)

func registerProbeD3D11() error {
	gstD3D11Once.Do(func() {
		defer func() {
			if recover() != nil {
				gstD3D11Err = errors.New("GStreamer D3D11 probe runtime is missing a required ABI symbol")
			}
		}()
		lib, err := gstLoadWindowsLibrary("gstd3d11-1.0-0.dll")
		if err != nil {
			gstD3D11Err = err
			return
		}
		purego.RegisterLibFunc(&gstD3D11New, lib, "gst_d3d11_device_new_for_adapter_luid")
		purego.RegisterLibFunc(&gstD3D11DeviceHandle, lib, "gst_d3d11_device_get_device_handle")
		purego.RegisterLibFunc(&gstD3D11ContextHandle, lib, "gst_d3d11_device_get_device_context_handle")
		purego.RegisterLibFunc(&gstD3D11ContextNew, lib, "gst_d3d11_context_new")
		purego.RegisterLibFunc(&gstD3D11Lock, lib, "gst_d3d11_device_lock")
		purego.RegisterLibFunc(&gstD3D11Unlock, lib, "gst_d3d11_device_unlock")
		purego.RegisterLibFunc(&gstIsD3D11Memory, lib, "gst_is_d3d11_memory")
		purego.RegisterLibFunc(&gstD3D11Resource, lib, "gst_d3d11_memory_get_resource_handle")
		purego.RegisterLibFunc(&gstD3D11TextureDesc, lib, "gst_d3d11_memory_get_texture_desc")
		purego.RegisterLibFunc(&gstD3D11Subresource, lib, "gst_d3d11_memory_get_subresource_index")
		purego.RegisterLibFunc(&gstProbeParseBin, gstCoreLibrary, "gst_parse_bin_from_description")
		purego.RegisterLibFunc(&gstProbeBinGetByName, gstCoreLibrary, "gst_bin_get_by_name")
		purego.RegisterLibFunc(&gstProbeSetContext, gstCoreLibrary, "gst_element_set_context")
		purego.RegisterLibFunc(&gstProbeRefSink, gstCoreLibrary, "gst_object_ref_sink")
		purego.RegisterLibFunc(&gstProbeBufferMemory, gstCoreLibrary, "gst_buffer_peek_memory")
		purego.RegisterLibFunc(&gstProbeMemoryCount, gstCoreLibrary, "gst_buffer_n_memory")
	})
	return gstD3D11Err
}

type gstProbeD3D11 struct {
	gstDevice, dev, immediate uintptr
	appSink                   uintptr
	width, height             int
	reader                    *device.Lease
	ring                      [3]sharedFrame
	pipe                      uintptr
	adapterLUID               int64
	decoder                   string
	provenSource              bool
}

func configureGStreamerProbeDecoder(mode string) (GStreamerProbeDecoder, error) {
	candidates, err := InspectGStreamerH264Adapters()
	if err != nil {
		return GStreamerProbeDecoder{}, err
	}
	var selected GStreamerProbeDecoder
	if mode == "" || mode == "native" || mode == "gpu-shared" {
		if len(candidates) == 0 {
			return selected, errors.New("GStreamer D3D11 plugin has no registered H.264 factories")
		}
		renderer, err := device.AcquireOnGPU()
		if err != nil {
			return selected, fmt.Errorf("GStreamer probe requires a hardware renderer: %w", err)
		}
		defer renderer.Release()
		adapter, err := device.IdentifyProbeAdapter(renderer.Device)
		if err != nil {
			return selected, err
		}
		if adapter.Software || adapter.LUID == 0 {
			return selected, errors.New("GStreamer probe cannot identify a hardware renderer adapter")
		}
		selected = selectGStreamerProbeDecoder(candidates, adapter.LUID)
		if selected.Factory == "" {
			return selected, fmt.Errorf("GStreamer D3D11 H.264 has no factory on the renderer adapter %#x (candidates=%v)", adapter.LUID, candidates)
		}
	}
	// The synthetic probe runs in a dedicated process with its own
	// registry. Suppress the other adapters before playbin autoplugs.
	for _, candidate := range candidates {
		factory := gstFactoryFind(candidate.Factory)
		if factory == 0 {
			return GStreamerProbeDecoder{}, fmt.Errorf("GStreamer D3D11 factory became unavailable: %s", candidate.Factory)
		}
		var rank uint32
		if candidate == selected {
			rank = 1024
		}
		gstProbeSetFeatureRank(factory, rank)
		gstObjectUnref(factory)
	}
	return selected, nil
}

func makeGStreamerProbeVideo(mode string, decoder GStreamerProbeDecoder) *gstProbeVideo {
	if mode != "gpu-shared" {
		return nil
	}
	d := &gstProbeD3D11{decoder: decoder.Factory, adapterLUID: decoder.AdapterLUID}
	return &gstProbeVideo{setup: d.setup, close: d.close, copy: d.copy}
}

func (d *gstProbeD3D11) setup(e *gstEngine) error {
	if err := registerProbeD3D11(); err != nil {
		return err
	}
	reader, err := device.AcquireOnGPU()
	if err != nil {
		return fmt.Errorf("GStreamer probe has no hardware renderer device: %w", err)
	}
	d.reader = reader
	adapter, err := device.IdentifyProbeAdapter(reader.Device)
	if err != nil || adapter.Software || adapter.LUID == 0 || adapter.LUID != d.adapterLUID {
		return fmt.Errorf("GStreamer probe cannot identify a hardware reader adapter: %v", err)
	}
	const bgraSupport, videoSupport = 0x20, 0x800
	d.gstDevice = gstD3D11New(adapter.LUID, bgraSupport|videoSupport)
	if d.gstDevice == 0 {
		return errors.New("GStreamer probe cannot create a D3D11 video device on the renderer adapter")
	}
	d.dev, d.immediate = gstD3D11DeviceHandle(d.gstDevice), gstD3D11ContextHandle(d.gstDevice)
	if d.dev == 0 || d.immediate == 0 {
		return errors.New("GStreamer probe has no D3D11 device or immediate context")
	}
	producer, err := device.IdentifyProbeAdapter(d.dev)
	if err != nil || producer.Software || producer.LUID != adapter.LUID {
		return fmt.Errorf("GStreamer probe producer adapter does not match renderer: %v", err)
	}
	// Reject CPU video at the input boundary and after the GPU converter.
	const description = `capsfilter caps="video/x-raw(memory:D3D11Memory),format=NV12" ! d3d11convert ! capsfilter caps="video/x-raw(memory:D3D11Memory),format=BGRA" ! appsink name=mygo_gpu_frames`
	var parseError uintptr
	bin := gstProbeParseBin(description, 1, &parseError)
	if parseError != 0 {
		gErrorFree(parseError)
	}
	if bin == 0 {
		return errors.New("GStreamer probe cannot construct its D3D11Memory sink")
	}
	gstProbeRefSink(bin)
	defer gstObjectUnref(bin)
	if parseError != 0 {
		return errors.New("GStreamer probe could not fully construct its D3D11Memory sink")
	}
	d.appSink = gstProbeBinGetByName(bin, "mygo_gpu_frames")
	if d.appSink == 0 {
		return errors.New("GStreamer probe D3D11Memory appsink missing")
	}
	context := gstD3D11ContextNew(d.gstDevice)
	if context == 0 {
		return errors.New("GStreamer probe cannot set the D3D11 context")
	}
	defer gstMiniObjectUnref(context)
	gstProbeSetContext(e.pipe, context)
	gstProbeSetContext(bin, context)
	const nativeVideo = 1 << 6
	flagsType := gTypeFromName("GstPlayFlags")
	if flagsType == 0 {
		return errors.New("GStreamer probe cannot require native video negotiation")
	}
	var flags gValue
	gValueInit(&flags, flagsType)
	gObjectGetProperty(e.pipe, "flags", &flags)
	gValueSetFlags(&flags, gValueGetFlags(&flags)|nativeVideo)
	gObjectSetProperty(e.pipe, "flags", &flags)
	gValueUnset(&flags)
	setProperty(e.pipe, "video-sink", gTypeObject, func(v *gValue) { gValueSetObject(v, bin) })
	e.sink, e.probeProducerLUID = d.appSink, producer.LUID
	d.pipe = e.pipe
	return nil
}

func (d *gstProbeD3D11) copy(slot int, buf, caps uintptr, w, h int) (*scene.Surface, error) {
	if !d.provenSource {
		factories, decoder, luid, memory := gstPipelineFactories(d.pipe)
		if luid != d.adapterLUID || memory != "D3D11Memory" || decoder != d.decoder ||
			slices.Contains(factories, "d3d11upload") || slices.Contains(factories, "d3d11download") {
			return nil, fmt.Errorf("GStreamer shared BGRA requires %q on adapter %#x without a system-memory intermediary (got decoder=%q LUID=%#x memory=%q factories=%v)", d.decoder, d.adapterLUID, decoder, luid, memory, factories)
		}
		d.provenSource = true
	}
	if !gstProbeCapsMemory(caps, probeD3D11Memory) || gstProbeMemoryCount(buf) != 1 {
		return nil, errors.New("GStreamer GPU probe requires one D3D11Memory block")
	}
	mem := gstProbeBufferMemory(buf, 0)
	if mem == 0 || gstIsD3D11Memory(mem) == 0 {
		return nil, errors.New("GStreamer GPU probe received non-D3D11 allocator memory")
	}
	const formatBGRA = 87
	var desc texture2DDesc
	if gstD3D11TextureDesc(mem, &desc) == 0 || desc.Format != formatBGRA ||
		desc.Usage != 0 || desc.CPUAccessFlags != 0 || desc.SampleCount != 1 ||
		desc.MipLevels != 1 || desc.Width < uint32(w) || desc.Height < uint32(h) ||
		desc.MiscFlags&0x100 != 0 {
		return nil, errors.New("GStreamer GPU probe received an incompatible BGRA texture")
	}
	subresource := gstD3D11Subresource(mem)
	src := gstD3D11Resource(mem)
	if subresource >= desc.ArraySize || src == 0 {
		return nil, errors.New("GStreamer GPU probe received an invalid texture subresource")
	}
	var owner uintptr
	const childGetDevice = 3
	call(src, childGetDevice, uintptr(unsafe.Pointer(&owner)))
	defer free(&owner)
	if owner != d.dev {
		return nil, errors.New("GStreamer BGRA texture belongs to a different D3D11 device")
	}
	if d.width == 0 {
		d.width, d.height = w, h
	} else if d.width != w || d.height != h {
		return nil, errors.New("GStreamer GPU probe requires a fixed synthetic rendition size")
	}
	f := &d.ring[slot]
	if f.tex == 0 {
		if err := gstMakeSharedFrame(d.dev, f, w, h); err != nil {
			return nil, err
		}
	}
	gstD3D11Lock(d.gstDevice)
	defer gstD3D11Unlock(d.gstDevice)
	switch hr := uint32(call(f.mutex, keyedAcquireSync, 0, 0)); hr {
	case 0:
	case 0x102: // WAIT_TIMEOUT: keep the last valid picture.
		return nil, nil
	default:
		return nil, fmt.Errorf("GStreamer shared BGRA AcquireSync: %#08x", hr)
	}
	const copySubresourceRegion, flush, getDeviceRemovedReason = 46, 111, 39
	box := [6]uint32{0, 0, 0, uint32(w), uint32(h), 1}
	call(d.immediate, copySubresourceRegion, f.tex, 0, 0, 0, 0, src, uintptr(subresource), uintptr(unsafe.Pointer(&box)))
	// Submit the producer's writes before handing the shared texture to
	// the renderer's device. The device lock and sample stay held here.
	call(d.immediate, flush)
	if hr := call(f.mutex, keyedReleaseSync, 0); hr != 0 {
		return nil, fmt.Errorf("GStreamer shared BGRA ReleaseSync: %#08x", uint32(hr))
	}
	if hr := call(d.dev, getDeviceRemovedReason); hr != 0 {
		return nil, fmt.Errorf("GStreamer D3D11 device removed: %#08x", uint32(hr))
	}
	return f.surface, nil
}

func gstMakeSharedFrame(dev uintptr, f *sharedFrame, w, h int) error {
	const bgra, shaderResource, renderTarget, keyedMutex, ntHandle = 87, 0x8, 0x20, 0x100, 0x800
	desc := texture2DDesc{
		Width: uint32(w), Height: uint32(h), MipLevels: 1, ArraySize: 1, Format: bgra, SampleCount: 1,
		BindFlags: shaderResource | renderTarget, MiscFlags: keyedMutex | ntHandle,
	}
	if hr := call(dev, devCreateTexture2D, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&f.tex))); hr != 0 {
		return fmt.Errorf("GStreamer create shared BGRA texture: %#08x", uint32(hr))
	}
	if hr := call(f.tex, comQueryInterface, uintptr(unsafe.Pointer(&iidIDXGIKeyedMutex)), uintptr(unsafe.Pointer(&f.mutex))); hr != 0 {
		return fmt.Errorf("GStreamer obtain BGRA keyed mutex: %#08x", uint32(hr))
	}
	var resource, handle uintptr
	if hr := call(f.tex, comQueryInterface, uintptr(unsafe.Pointer(&iidIDXGIResource1)), uintptr(unsafe.Pointer(&resource))); hr != 0 {
		return fmt.Errorf("GStreamer obtain shared DXGI resource: %#08x", uint32(hr))
	}
	defer free(&resource)
	const readWriteAccess = 0x80000001
	if hr := call(resource, resourceCreateSharedHandle, 0, readWriteAccess, 0, uintptr(unsafe.Pointer(&handle))); hr != 0 {
		return fmt.Errorf("GStreamer create shared BGRA NT handle: %#08x", uint32(hr))
	}
	f.surface = &scene.Surface{Format: scene.SurfaceBGRA, Native: handle, NativeID: lastShared.Add(1)}
	runtime.AddCleanup(f.surface, func(h uintptr) { syscall.CloseHandle(syscall.Handle(h)) }, handle)
	return nil
}

func (d *gstProbeD3D11) close() {
	for i := range d.ring {
		frame := &d.ring[i]
		free(&frame.mutex)
		free(&frame.tex)
		frame.surface = nil
	}
	if d.appSink != 0 {
		gstObjectUnref(d.appSink)
	}
	if d.gstDevice != 0 {
		gstObjectUnref(d.gstDevice)
	}
	if d.reader != nil {
		d.reader.Release()
	}
}
