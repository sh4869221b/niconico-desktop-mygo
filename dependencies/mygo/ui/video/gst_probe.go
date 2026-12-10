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
	Factories          []string
	VideoPTS, AudioPTS time.Duration
	VideoOK, AudioOK   bool
	VideoMaxBuffers    uint32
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
	if err := registerGStreamerProbe(); err != nil {
		return nil, nil, err
	}
	var major, minor, micro, nano uint32
	gstVersion(&major, &minor, &micro, &nano)
	if major != 1 || minor < 22 {
		return nil, nil, fmt.Errorf("GStreamer %d.%d.%d lacks the required 1.22+ adaptive demux ABI", major, minor, micro)
	}
	required := []string{"playbin3", "hlsdemux2", "souphttpsrc", "qtdemux", "h264parse", "aacparse", "appsink", "fakesink"}
	if runtime.GOOS == "windows" {
		switch os.Getenv("NICONICO_MYGO_GST_TEST_DECODERS") {
		case "", "native":
			required = append(required, "d3d11h264dec", "mfaacdec")
		case "mf-aac":
			required = append(required, "mfaacdec")
		case "software":
		default:
			return nil, nil, errors.New("unknown GStreamer probe decoder mode")
		}
	}
	for _, name := range required {
		factory := gstFactoryFind(name)
		if factory == 0 {
			return nil, nil, fmt.Errorf("GStreamer probe missing factory %s", name)
		}
		gstObjectUnref(factory)
	}
	e, err := newGStreamerEngine(source{url: address}, &gstOpenProbe{
		observe: gstSampleTime,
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

func (e *gstEngine) probeSnapshot() GStreamerProbeSnapshot {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return GStreamerProbeSnapshot{}
	}
	s := GStreamerProbeSnapshot{Factories: gstPipelineFactories(e.pipe), VideoMaxBuffers: gstProbeGetMaxBuffers(e.sink)}
	if e.latest >= 0 {
		frame := e.ring[e.latest]
		s.VideoPTS, s.VideoOK = frame.pts, frame.ptsOK
	}
	if sample := lastSample(e.audioProbe); sample != 0 {
		s.AudioPTS, s.AudioOK = gstSampleTime(sample)
		gstMiniObjectUnref(sample)
	}
	return s
}

func gstPipelineFactories(pipe uintptr) []string {
	it := gstBinIterateRecurse(pipe)
	if it == 0 {
		return nil
	}
	defer gstIteratorFree(it)
	var v gValue
	var result []string
	for range 4096 {
		switch gstIteratorNext(it, &v) {
		case 1: // GST_ITERATOR_OK
			if f := gstElementGetFactory(gstValueGetObject(&v)); f != 0 {
				if name := gstObjectGetName(f); name != 0 {
					s := goString((*byte)(gstCPtr(name)))
					gFree(name)
					if !slices.Contains(result, s) {
						result = append(result, s)
					}
				}
			}
			gValueUnset(&v)
		case 2: // GST_ITERATOR_RESYNC
			result = result[:0]
			gstIteratorResync(it)
		default:
			sort.Strings(result)
			return result
		}
	}
	return nil
}
