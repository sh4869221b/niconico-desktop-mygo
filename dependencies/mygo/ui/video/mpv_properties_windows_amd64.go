//go:build mygo_experiment_mpv

package video

import (
	"math"
	"syscall"
	"unsafe"
)

const (
	mpvPropVersion = iota + 1
	mpvPropDecoder
	mpvPropAudioOut
	mpvPropVideoOut
	mpvPropW
	mpvPropH
	mpvPropDuration
	mpvPropPosition
	mpvPropAudioPTS
	mpvPropAVSync
	mpvPropBuffering
	mpvPropSeeking
	mpvPropEOF
	mpvPropVolume
	mpvPropMute
	mpvPropDecoderDrops
	mpvPropOutputDrops
	mpvPropSourceW
	mpvPropSourceH
	mpvPropCodec
	mpvPropDecoderName
	mpvPropDecodeFormat
	mpvPropBackingFormat
	mpvPropVOFormat
	mpvPropFPS
	mpvPropPause
)

func (e *mpvEngine) observe() error {
	properties := []struct {
		name   string
		format uintptr
	}{
		{"mpv-version", mpvFormatString}, {"hwdec-current", mpvFormatString},
		{"current-ao", mpvFormatString}, {"current-vo", mpvFormatString},
		{"dwidth", mpvFormatInt64}, {"dheight", mpvFormatInt64},
		{"duration", mpvFormatDouble}, {"time-pos", mpvFormatDouble},
		{"audio-pts", mpvFormatDouble}, {"avsync", mpvFormatDouble},
		{"paused-for-cache", mpvFormatFlag}, {"seeking", mpvFormatFlag}, {"eof-reached", mpvFormatFlag},
		{"volume", mpvFormatDouble}, {"mute", mpvFormatFlag},
		{"decoder-frame-drop-count", mpvFormatInt64}, {"frame-drop-count", mpvFormatInt64},
		{"video-params/w", mpvFormatInt64}, {"video-params/h", mpvFormatInt64},
		{"video-format", mpvFormatString}, {"current-tracks/video/decoder", mpvFormatString},
		{"video-dec-params/pixelformat", mpvFormatString}, {"video-dec-params/hw-pixelformat", mpvFormatString},
		{"video-out-params/pixelformat", mpvFormatString}, {"container-fps", mpvFormatDouble}, {"pause", mpvFormatFlag},
	}
	if !e.gpuFixture {
		properties = properties[:mpvPropSourceH]
	}
	for i, property := range properties {
		name, _ := syscall.BytePtrFromString(property.name)
		status := int32(mpvCall(e.api.observe, e.handle, uintptr(i+1), uintptr(unsafe.Pointer(name)), property.format))
		if err := mpvCheck(property.name, status); err != nil {
			return err
		}
	}
	return nil
}

// property runs under mu. Per-frame clock updates do not schedule their own
// UI work because the render callback already invalidates the player view.
func (e *mpvEngine) property(id uint64, p *mpvEventProperty) bool {
	switch id {
	case mpvPropVersion:
		e.stats.Version = p.stringValue()
	case mpvPropDecoder:
		e.stats.Decoder = p.stringValue()
		if e.gpuFixture {
			e.decodeValue(&e.decode.HWDec, &e.lastAvailable.HWDec, e.stats.Decoder)
		}
	case mpvPropCodec:
		e.decodeValue(&e.decode.Codec, &e.lastAvailable.Codec, p.stringValue())
	case mpvPropDecoderName:
		e.decodeValue(&e.decode.DecoderName, &e.lastAvailable.DecoderName, p.stringValue())
	case mpvPropDecodeFormat:
		e.decodeValue(&e.decode.DecoderFormat, &e.lastAvailable.DecoderFormat, p.stringValue())
	case mpvPropBackingFormat:
		e.decodeValue(&e.decode.BackingFormat, &e.lastAvailable.BackingFormat, p.stringValue())
	case mpvPropVOFormat:
		e.decodeValue(&e.decode.VOFormat, &e.lastAvailable.VOFormat, p.stringValue())
	case mpvPropPause:
		e.stats.GPU.BackendPaused = p.flagValue()
	case mpvPropFPS:
		if fps, ok := p.doubleValue(); ok {
			e.stats.GPU.ContainerFPS = fps
		}
	case mpvPropAudioOut:
		e.stats.AudioOut = p.stringValue()
	case mpvPropVideoOut:
		e.stats.VideoOut = p.stringValue()
	case mpvPropSourceW:
		e.stats.SourceWidth = int(p.intValue())
	case mpvPropSourceH:
		e.stats.SourceHeight = int(p.intValue())
	case mpvPropW:
		e.width = int(p.intValue())
	case mpvPropH:
		e.height = int(p.intValue())
	case mpvPropDuration:
		value, ok := p.doubleValue()
		e.terminal.DurationKnown = ok && value >= 0
		if ok && value >= 0 {
			e.duration = mpvDuration(value)
		}
	case mpvPropPosition:
		value, ok := p.doubleValue()
		if g := e.guest; g != nil {
			g.Clock(GuestCursor, g.now(), int64(math.Round(value*1000)), ok)
		}
		if ok {
			e.stats.Position = mpvDuration(max(0, value))
		}
		e.positionKnown = ok
		return e.confirmSeek()
	case mpvPropAudioPTS:
		value, ok := p.doubleValue()
		if g := e.guest; g != nil {
			g.Clock(GuestAudio, g.now(), int64(math.Round(value*1000)), ok)
		}
		e.stats.AudioPTS, e.stats.AudioClock = mpvDuration(value), ok
		if ok {
			pts := e.stats.AudioPTS
			if e.stats.AudioSamples == 0 || pts < e.stats.MinAudioPTS {
				e.stats.MinAudioPTS = pts
			}
			if e.stats.AudioSamples == 0 || pts > e.stats.MaxAudioPTS {
				e.stats.MaxAudioPTS = pts
			}
			e.stats.AudioSamples++
		}
		return false
	case mpvPropAVSync:
		value, ok := p.doubleValue()
		e.stats.AVSync, e.stats.AVSyncKnown = mpvDuration(value), ok
		return false
	case mpvPropBuffering:
		e.buffering = p.flagValue()
		if e.guest != nil {
			e.guest.Data.Now.Buffering = e.buffering
		}
	case mpvPropSeeking:
		e.seeking = p.flagValue()
		if e.guest != nil {
			e.guest.Data.Now.Seeking = e.seeking
		}
		e.confirmSeek()
	case mpvPropEOF:
		e.terminal.EOFKnown = p != nil && p.format == mpvFormatFlag && p.data != nil
		e.eof = p.flagValue()
		if g := e.guest; g != nil && e.eof && !g.Data.FirstEOF.Known {
			now := g.now()
			g.First(&g.Data.FirstEOF, now)
			m := g.Data.Now
			m.WallMS = now
			g.Data.AtEOF = &m
		}
		e.confirmSeek()
	case mpvPropVolume:
		e.stats.Volume, _ = p.doubleValue()
	case mpvPropMute:
		e.stats.Muted = p.flagValue()
	case mpvPropDecoderDrops:
		e.stats.DecoderDrops = p.intValue()
		return false
	case mpvPropOutputDrops:
		e.stats.OutputDrops = p.intValue()
		return false
	default:
		return false
	}
	return true
}

func (p *mpvEventProperty) stringValue() string {
	if p != nil && p.format == mpvFormatString && p.data != nil {
		return mpvString(*(**byte)(p.data))
	}
	return ""
}

func (p *mpvEventProperty) intValue() int64 {
	if p != nil && p.format == mpvFormatInt64 && p.data != nil {
		return *(*int64)(p.data)
	}
	return 0
}

func (p *mpvEventProperty) doubleValue() (float64, bool) {
	if p != nil && p.format == mpvFormatDouble && p.data != nil {
		v := *(*float64)(p.data)
		if !math.IsNaN(v) && !math.IsInf(v, 0) && math.Abs(v) < 1e9 {
			return v, true
		}
	}
	return 0, false
}

func (p *mpvEventProperty) flagValue() bool {
	return p != nil && p.format == mpvFormatFlag && p.data != nil && *(*int32)(p.data) != 0
}

// Initial unavailable notifications carry no evidence. A substantive change
// on this single-stream fixture invalidates the path even if it switches back.
func (e *mpvEngine) decodeValue(dst, last *string, value string) {
	if value != "" {
		if *last != "" && *last != value {
			e.stats.GPU.DecodeChanged = true
		}
		*last = value
	}
	*dst = value
}
