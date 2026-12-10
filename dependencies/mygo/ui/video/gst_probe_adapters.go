//go:build mygo_gstreamer_probe && ((linux && !android && (amd64 || arm64)) || (windows && amd64))

package video

import (
	"sort"
	"strconv"
	"strings"

	"github.com/ebitengine/purego"
)

type GStreamerProbeDecoder struct {
	Factory     string
	AdapterLUID int64
}

var (
	gstProbeFeaturesByPlugin func(uintptr, string) uintptr
	gstProbeFeatureListFree  func(uintptr)
	gstProbeSetFeatureRank   func(uintptr, uint32)
)

func registerProbeDecoderFeatures() {
	purego.RegisterLibFunc(&gstProbeFeaturesByPlugin, gstCoreLibrary, "gst_registry_get_feature_list_by_plugin")
	purego.RegisterLibFunc(&gstProbeFeatureListFree, gstCoreLibrary, "gst_plugin_feature_list_free")
	purego.RegisterLibFunc(&gstProbeSetFeatureRank, gstCoreLibrary, "gst_plugin_feature_set_rank")
}

func isGStreamerProbeD3D11H264(name string) bool {
	if name == "d3d11h264dec" {
		return true
	}
	suffix, ok := strings.CutPrefix(name, "d3d11h264device")
	index, exactEnd := strings.CutSuffix(suffix, "dec")
	if !ok || !exactEnd || index == "" || index[0] < '1' || index[0] > '9' {
		return false
	}
	_, err := strconv.ParseUint(index, 10, 32)
	return err == nil
}

// InspectGStreamerH264Adapters reads LUIDs from the decoder factories
// registered by the D3D11 plugin. A zero LUID means it could not be read.
func InspectGStreamerH264Adapters() ([]GStreamerProbeDecoder, error) {
	if err := registerGStreamerProbe(); err != nil {
		return nil, err
	}
	plugin := gstPluginLoadByName("d3d11")
	if plugin == 0 {
		return nil, nil
	}
	defer gstObjectUnref(plugin)
	first := gstProbeFeaturesByPlugin(gstRegistryGet(), "d3d11")
	if first == 0 {
		return nil, nil
	}
	defer gstProbeFeatureListFree(first)
	type gList struct{ data, next, previous uintptr }
	var decoders []GStreamerProbeDecoder
	for node := first; node != 0; {
		item := (*gList)(gstCPtr(node))
		node = item.next
		name := gstProbeObjectName(item.data)
		if !isGStreamerProbeD3D11H264(name) {
			continue
		}
		decoder := GStreamerProbeDecoder{Factory: name}
		if element := gstElementFactoryMake(name, ""); element != 0 {
			decoder.AdapterLUID = gstProbeAdapterLUID(element)
			gstObjectUnref(element)
		}
		decoders = append(decoders, decoder)
	}
	sort.Slice(decoders, func(i, j int) bool { return decoders[i].Factory < decoders[j].Factory })
	return decoders, nil
}

func selectGStreamerProbeDecoder(decoders []GStreamerProbeDecoder, rendererLUID int64) GStreamerProbeDecoder {
	if rendererLUID == 0 {
		return GStreamerProbeDecoder{}
	}
	var best GStreamerProbeDecoder
	for _, decoder := range decoders {
		if decoder.AdapterLUID == rendererLUID && isGStreamerProbeD3D11H264(decoder.Factory) &&
			(best.Factory == "" || decoder.Factory < best.Factory) {
			best = decoder
		}
	}
	return best
}

func gstProbeAdapterLUID(element uintptr) int64 {
	const gTypeInt64 = 10 << 2
	var v gValue
	gValueInit(&v, gTypeInt64)
	gObjectGetProperty(element, "adapter-luid", &v)
	luid := gstValueGetInt64(&v)
	gValueUnset(&v)
	return luid
}

func gstProbeObjectName(object uintptr) string {
	if name := gstObjectGetName(object); name != 0 {
		s := goString((*byte)(gstCPtr(name)))
		gFree(name)
		return s
	}
	return ""
}
