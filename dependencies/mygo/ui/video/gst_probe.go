//go:build mygo_gstreamer_probe && ((linux && !android && (amd64 || arm64)) || (windows && amd64))

package video

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"runtime"
	"slices"
	"sort"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/egoist/mygo/ui"
)

// GStreamerProbeSnapshot describes a synthetic pipeline only. Audio is
// consumed by a synchronized fakesink so that this probe needs no endpoint.
type GStreamerProbeSnapshot struct {
	Factories                           []string
	VideoPTS, AudioPTS                  time.Duration
	VideoSegmentStart                   time.Duration
	FirstVideoPTS                       time.Duration
	FirstVideoOK                        bool
	VideoOK, AudioOK                    bool
	VideoMaxBuffers                     uint32
	CPUCopies, GPUCopies, GPUContention uint64
	DecoderLUID, ProducerLUID           int64
	DecoderD3D11Memory, SurfaceMemory   string
	DecoderFactory, RequiredDecoder     string
}

var (
	gstProbeOnce           sync.Once
	gstProbeErr            error
	gstFactoryFind         func(string) uintptr
	gstRegistryGet         func() uintptr
	gstRegistryFindPlugin  func(uintptr, string) uintptr
	gstPluginLoadByName    func(string) uintptr
	gstVersion             func(*uint32, *uint32, *uint32, *uint32)
	gstProbeGetMaxBuffers  func(uintptr) uint32
	gstSampleGetSegment    func(uintptr) uintptr
	gstSegmentToStreamTime func(uintptr, int32, uint64) uint64
	gstBinIterateRecurse   func(uintptr) uintptr
	gstIteratorNext        func(uintptr, *gValue) int32
	gstIteratorResync      func(uintptr)
	gstIteratorFree        func(uintptr)
	gstElementGetFactory   func(uintptr) uintptr
	gstObjectGetName       func(uintptr) uintptr
	gstValueGetObject      func(*gValue) uintptr
	gstValueGetInt64       func(*gValue) int64
	gstElementStaticPad    func(uintptr, string) uintptr
	gstPadCurrentCaps      func(uintptr) uintptr
	gstCapsFeatures        func(uintptr, uint32) uintptr
	gstFeaturesContain     func(uintptr, string) int32
	gstFeaturesAreAny      func(uintptr) int32
)

func registerGStreamerProbe() error {
	if err := loadGStreamer(); err != nil {
		return err
	}
	gstProbeOnce.Do(func() {
		defer func() {
			if recover() != nil {
				gstProbeErr = errors.New("GStreamer probe runtime is missing a required ABI symbol")
			}
		}()
		purego.RegisterLibFunc(&gstFactoryFind, gstCoreLibrary, "gst_element_factory_find")
		purego.RegisterLibFunc(&gstRegistryGet, gstCoreLibrary, "gst_registry_get")
		purego.RegisterLibFunc(&gstRegistryFindPlugin, gstCoreLibrary, "gst_registry_find_plugin")
		purego.RegisterLibFunc(&gstPluginLoadByName, gstCoreLibrary, "gst_plugin_load_by_name")
		purego.RegisterLibFunc(&gstVersion, gstCoreLibrary, "gst_version")
		purego.RegisterLibFunc(&gstProbeGetMaxBuffers, gstAppLibrary, "gst_app_sink_get_max_buffers")
		purego.RegisterLibFunc(&gstSampleGetSegment, gstCoreLibrary, "gst_sample_get_segment")
		purego.RegisterLibFunc(&gstSegmentToStreamTime, gstCoreLibrary, "gst_segment_to_stream_time")
		purego.RegisterLibFunc(&gstBinIterateRecurse, gstCoreLibrary, "gst_bin_iterate_recurse")
		purego.RegisterLibFunc(&gstIteratorNext, gstCoreLibrary, "gst_iterator_next")
		purego.RegisterLibFunc(&gstIteratorResync, gstCoreLibrary, "gst_iterator_resync")
		purego.RegisterLibFunc(&gstIteratorFree, gstCoreLibrary, "gst_iterator_free")
		purego.RegisterLibFunc(&gstElementGetFactory, gstCoreLibrary, "gst_element_get_factory")
		purego.RegisterLibFunc(&gstObjectGetName, gstCoreLibrary, "gst_object_get_name")
		purego.RegisterLibFunc(&gstValueGetObject, gstGObjectLibrary, "g_value_get_object")
		purego.RegisterLibFunc(&gstValueGetInt64, gstGObjectLibrary, "g_value_get_int64")
		purego.RegisterLibFunc(&gstElementStaticPad, gstCoreLibrary, "gst_element_get_static_pad")
		purego.RegisterLibFunc(&gstPadCurrentCaps, gstCoreLibrary, "gst_pad_get_current_caps")
		purego.RegisterLibFunc(&gstCapsFeatures, gstCoreLibrary, "gst_caps_get_features")
		purego.RegisterLibFunc(&gstFeaturesContain, gstCoreLibrary, "gst_caps_features_contains")
		purego.RegisterLibFunc(&gstFeaturesAreAny, gstCoreLibrary, "gst_caps_features_is_any")
		registerProbeDecoderFeatures()
	})
	return gstProbeErr
}

// GStreamerProbePlugin separates cached registration from plugin loading and
// whether the decoder factory actually exists on this runtime and adapter.
type GStreamerProbePlugin struct {
	Plugin, Factory                    string
	Registered, Loaded, FactoryPresent bool
}

func InspectGStreamerProbe() (string, []GStreamerProbePlugin, error) {
	if err := registerGStreamerProbe(); err != nil {
		return "", nil, err
	}
	var major, minor, micro, nano uint32
	gstVersion(&major, &minor, &micro, &nano)
	version := fmt.Sprintf("%d.%d.%d", major, minor, micro)
	probes := []GStreamerProbePlugin{
		{Plugin: "d3d11", Factory: "d3d11h264dec"},
		{Plugin: "mediafoundation", Factory: "mfaacdec"},
	}
	registry := gstRegistryGet()
	for i := range probes {
		p := &probes[i]
		if saved := gstRegistryFindPlugin(registry, p.Plugin); saved != 0 {
			p.Registered = true
			gstObjectUnref(saved)
		}
		if loaded := gstPluginLoadByName(p.Plugin); loaded != 0 {
			p.Loaded = true
			gstObjectUnref(loaded)
		}
		if f := gstFactoryFind(p.Factory); f != 0 {
			p.FactoryPresent = true
			gstObjectUnref(f)
		}
	}
	return version, probes, nil
}

// OpenGStreamerHLSProbe is an isolated, silent diagnostic entry point. It
// does not replace OpenURL or accept production/CDN URLs or credentials.
func OpenGStreamerHLSProbe(address string) (*ui.VideoPlayer, func() GStreamerProbeSnapshot, error) {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Port() == "" ||
		u.User != nil || u.Path != "/master.m3u8" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, nil, errors.New("GStreamer probe requires a synthetic loopback master playlist")
	}
	mode := os.Getenv("NICONICO_MYGO_GST_TEST_DECODERS")
	required, err := gstProbeRequiredFactories(runtime.GOOS, mode)
	if err != nil {
		return nil, nil, err
	}
	if err := registerGStreamerProbe(); err != nil {
		return nil, nil, err
	}
	var major, minor, micro, nano uint32
	gstVersion(&major, &minor, &micro, &nano)
	if major != 1 || minor < 22 {
		return nil, nil, fmt.Errorf("GStreamer %d.%d.%d lacks the required 1.22+ adaptive demux ABI", major, minor, micro)
	}
	if mode == "gpu-shared" && (minor != 28 || micro != 9) {
		return nil, nil, fmt.Errorf("GStreamer shared-D3D11 probe requires 1.28.9, got %d.%d.%d", major, minor, micro)
	}
	for _, name := range required {
		factory := gstFactoryFind(name)
		if factory == 0 {
			return nil, nil, fmt.Errorf("GStreamer probe missing factory %s", name)
		}
		gstObjectUnref(factory)
	}
	decoder, err := configureGStreamerProbeDecoder(mode)
	if err != nil {
		return nil, nil, err
	}
	e, err := newGStreamerEngine(source{url: address}, &gstOpenProbe{
		observe: gstSampleTime,
		segment: gstProbeSampleSegmentTime,
		video:   makeGStreamerProbeVideo(mode, decoder),
		decoder: decoder.Factory,
		prepare: func(e *gstEngine) error {
			e.audioProbe = gstElementFactoryMake("fakesink", "probe-audio")
			if e.audioProbe == 0 {
				return errors.New("GStreamer probe could not create an audio sink")
			}
			setProperty(e.audioProbe, "sync", gTypeBoolean, func(v *gValue) { gValueSetBoolean(v, true) })
			setProperty(e.pipe, "audio-sink", gTypeObject, func(v *gValue) { gValueSetObject(v, e.audioProbe) })
			return nil
		},
	})
	if err != nil {
		return nil, nil, err
	}
	return ui.NewEngineVideoPlayer(e), e.probeSnapshot, nil
}

func gstProbeRequiredFactories(platform, mode string) ([]string, error) {
	required := []string{"playbin3", "hlsdemux2", "souphttpsrc", "qtdemux", "h264parse", "aacparse", "appsink", "fakesink"}
	if platform != "windows" {
		if mode == "" || mode == "software" {
			return required, nil
		}
		return nil, errors.New("requested GStreamer probe mode requires Windows")
	}
	switch mode {
	case "", "native":
		return append(required, "mfaacdec"), nil
	case "gpu-shared":
		return append(required, "mfaacdec", "d3d11convert", "capsfilter"), nil
	case "mf-aac":
		return append(required, "mfaacdec"), nil
	case "software":
		return required, nil
	default:
		return nil, errors.New("unknown GStreamer probe decoder mode")
	}
}

func gstProbeCapsMemory(caps uintptr, feature string) bool {
	features := gstCapsFeatures(caps, 0)
	return features != 0 && gstFeaturesAreAny(features) == 0 && gstFeaturesContain(features, feature) != 0
}

func gstSampleTime(sample uintptr) (time.Duration, bool) {
	if sample == 0 {
		return 0, false
	}
	buf, seg := gstSampleGetBuffer(sample), gstSampleGetSegment(sample)
	if buf == 0 || seg == 0 {
		return 0, false
	}
	pts := *(*uint64)(unsafe.Add(gstCPtr(buf), gstBufferPTSOffset))
	if pts == ^uint64(0) {
		return 0, false
	}
	position := gstSegmentToStreamTime(seg, gstFormatTime, pts)
	if position > uint64(1<<63-1) {
		return 0, false
	}
	return time.Duration(position), true
}

func gstProbeSampleSegmentTime(sample uintptr) time.Duration {
	// Public GstSegment ABI on 64-bit targets. time is the stream time
	// corresponding to start in an accurate, rate-one seek segment.
	type segmentHeader struct {
		flags                                 uint32
		rate, appliedRate                     float64
		format                                int32
		base, offset, start, stop, streamTime uint64
	}
	p := gstSampleGetSegment(sample)
	if p == 0 {
		return -1
	}
	s := (*segmentHeader)(gstCPtr(p))
	if s.format != gstFormatTime || s.streamTime > uint64(1<<63-1) {
		return -1
	}
	return time.Duration(s.streamTime)
}

func (e *gstEngine) probeSnapshot() GStreamerProbeSnapshot {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return GStreamerProbeSnapshot{}
	}
	var s GStreamerProbeSnapshot
	s.VideoMaxBuffers = gstProbeGetMaxBuffers(e.sink)
	s.Factories, s.DecoderFactory, s.DecoderLUID, s.DecoderD3D11Memory = gstPipelineFactories(e.pipe)
	s.RequiredDecoder = e.probeDecoder
	s.CPUCopies, s.GPUCopies, s.GPUContention = e.probeCPUCopies, e.probeGPUCopies, e.probeBusyFrames
	s.ProducerLUID = e.probeProducerLUID
	s.FirstVideoPTS, s.FirstVideoOK = e.probeFirstVideoPTS, e.probeFirstVideoOK
	if e.latest >= 0 {
		frame := e.ring[e.latest]
		s.VideoPTS, s.VideoOK = frame.pts, frame.ptsOK
		s.VideoSegmentStart = frame.segment
		if frame.native != nil {
			s.SurfaceMemory = "D3D11-shared-BGRA"
		} else {
			s.SurfaceMemory = "CPU-NV12"
		}
	}
	if sample := lastSample(e.audioProbe); sample != 0 {
		s.AudioPTS, s.AudioOK = gstSampleTime(sample)
		gstMiniObjectUnref(sample)
	}
	return s
}

func gstPipelineFactories(pipe uintptr) ([]string, string, int64, string) {
	it := gstBinIterateRecurse(pipe)
	if it == 0 {
		return nil, "", 0, ""
	}
	defer gstIteratorFree(it)
	var v gValue
	var result []string
	var luid int64
	var decoder, decoderMemory string
	for range 4096 {
		switch gstIteratorNext(it, &v) {
		case 1: // GST_ITERATOR_OK
			element := gstValueGetObject(&v)
			if f := gstElementGetFactory(element); f != 0 {
				if s := gstProbeObjectName(f); s != "" {
					if !slices.Contains(result, s) {
						result = append(result, s)
					}
					if isGStreamerProbeD3D11H264(s) {
						if decoder == "" {
							decoder = s
							luid, decoderMemory = gstProbeDecoderMemory(element)
						} else {
							decoder, luid, decoderMemory = "ambiguous", 0, ""
						}
					}
				}
			}
			gValueUnset(&v)
		case 2: // GST_ITERATOR_RESYNC
			result = result[:0]
			decoder, luid, decoderMemory = "", 0, ""
			gstIteratorResync(it)
		default:
			sort.Strings(result)
			return result, decoder, luid, decoderMemory
		}
	}
	return nil, "", 0, ""
}

func gstProbeDecoderMemory(element uintptr) (int64, string) {
	luid := gstProbeAdapterLUID(element)
	pad := gstElementStaticPad(element, "src")
	if pad == 0 {
		return luid, ""
	}
	defer gstObjectUnref(pad)
	caps := gstPadCurrentCaps(pad)
	if caps == 0 {
		return luid, ""
	}
	defer gstMiniObjectUnref(caps)
	switch {
	case gstProbeCapsMemory(caps, "memory:D3D11Memory"):
		return luid, "D3D11Memory"
	case gstProbeCapsMemory(caps, "memory:SystemMemory"):
		return luid, "SystemMemory"
	default:
		return luid, "other"
	}
}
