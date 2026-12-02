//go:build mygo_ffmpeg && windows && (amd64 || arm64)

package video

import (
	"context"
	"encoding/binary"
	"fmt"
	"runtime"
	"time"
	"unsafe"
)

var (
	ffmpegCoUninitialize = ole32.NewProc("CoUninitialize")

	wasapiEnumeratorClass = guid{0xbcde0395, 0xe52f, 0x467c, [8]byte{0x8e, 0x3d, 0xc4, 0x57, 0x92, 0x91, 0x69, 0x2e}}
	wasapiEnumeratorIID   = guid{0xa95664d2, 0x9614, 0x4f35, [8]byte{0xa7, 0x46, 0xde, 0x8d, 0xb6, 0x36, 0x17, 0xe6}}
	wasapiClientIID       = guid{0x1cb9ad4c, 0xdbfa, 0x4c32, [8]byte{0xb1, 0x78, 0xc2, 0xf5, 0x68, 0xa7, 0x03, 0xb2}}
	wasapiRenderIID       = guid{0xf294acfc, 0x3146, 0x4483, [8]byte{0xa7, 0xbf, 0xad, 0xdc, 0xa7, 0xc2, 0x60, 0xe2}}
	wasapiClockIID        = guid{0xcd63314f, 0x3fba, 0x4a1b, [8]byte{0x81, 0x2c, 0xef, 0x96, 0x35, 0x87, 0x28, 0xe7}}

	// A newly selected quality cannot start audio while the previous
	// experimental stream still owns the endpoint.
	ffmpegWASAPIOwner = make(chan struct{}, 1)
)

const (
	mmGetDefaultEndpoint = 4
	mmActivate           = 3
	audioInitialize      = 3
	audioBufferSize      = 4
	audioPadding         = 6
	audioStart           = 10
	audioStop            = 11
	audioReset           = 12
	audioGetService      = 14
	renderGetBuffer      = 3
	renderReleaseBuffer  = 4
	clockGetFrequency    = 3
	clockGetPosition     = 4
)

type wasapiPlayback struct {
	client, render, clock uintptr
	size                  uint32
	frequency             uint64
}

func openFFmpegWASAPI(ctx context.Context) (_ ffmpegAudio, err error) {
	select {
	case ffmpegWASAPIOwner <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	// All COM calls, including destruction, run on the decoder worker's
	// OS thread. CoInitializeEx(COINIT_MULTITHREADED) also accepts S_FALSE.
	runtime.LockOSThread()
	hr, _, _ := procCoInitializeEx.Call(0, 0)
	if err := wasapiError("CoInitializeEx", hr); err != nil {
		runtime.UnlockOSThread()
		<-ffmpegWASAPIOwner
		return nil, err
	}
	s := &wasapiPlayback{}
	defer func() {
		if err != nil {
			s.close()
		}
	}()
	const inProcessServer = 1
	var enumerator uintptr
	hr, _, _ = procCoCreateInstance.Call(uintptr(unsafe.Pointer(&wasapiEnumeratorClass)), 0, inProcessServer,
		uintptr(unsafe.Pointer(&wasapiEnumeratorIID)), uintptr(unsafe.Pointer(&enumerator)))
	if err := wasapiError("CreateDeviceEnumerator", hr); err != nil {
		return nil, err
	}
	defer call(enumerator, comRelease)
	var endpoint uintptr
	const renderEndpoint, multimediaRole = 0, 1
	if err := wasapiError("GetDefaultAudioEndpoint", call(enumerator, mmGetDefaultEndpoint, renderEndpoint, multimediaRole,
		uintptr(unsafe.Pointer(&endpoint)))); err != nil {
		return nil, err
	}
	defer call(endpoint, comRelease)
	const allContexts = 23
	if err := wasapiError("Activate", call(endpoint, mmActivate, uintptr(unsafe.Pointer(&wasapiClientIID)),
		allContexts, 0, uintptr(unsafe.Pointer(&s.client)))); err != nil {
		return nil, err
	}
	// WAVEFORMATEX is packed in the Windows SDK.
	var format [18]byte
	le := binary.LittleEndian
	le.PutUint16(format[0:], 1) // PCM
	le.PutUint16(format[2:], 2) // stereo
	le.PutUint32(format[4:], ffmpegSampleRate)
	le.PutUint32(format[8:], ffmpegSampleRate*ffmpegBlockAlign)
	le.PutUint16(format[12:], ffmpegBlockAlign)
	le.PutUint16(format[14:], 16)
	const shared, autoConvert, resampleQuality, noPersist = 0, 0x80000000, 0x08000000, 0x00080000
	const buffer100ns = 400000 // requested 40 ms
	if err := wasapiError("Initialize", call(s.client, audioInitialize, shared, autoConvert|resampleQuality|noPersist,
		buffer100ns, 0, uintptr(unsafe.Pointer(&format[0])), 0)); err != nil {
		return nil, err
	}
	if err := wasapiError("GetBufferSize", call(s.client, audioBufferSize, uintptr(unsafe.Pointer(&s.size)))); err != nil {
		return nil, err
	}
	if err := s.getService("IAudioRenderClient", &wasapiRenderIID, &s.render); err != nil {
		return nil, err
	}
	if err := s.getService("IAudioClock", &wasapiClockIID, &s.clock); err != nil {
		return nil, err
	}
	if err := wasapiError("GetFrequency", call(s.clock, clockGetFrequency, uintptr(unsafe.Pointer(&s.frequency)))); err != nil {
		return nil, err
	}
	if s.frequency == 0 || s.size == 0 {
		return nil, fmt.Errorf("WASAPI returned an empty clock or buffer")
	}
	return s, nil
}

func wasapiError(action string, hr uintptr) error {
	if failed(hr) {
		return fmt.Errorf("WASAPI %s (0x%08X)", action, uint32(hr))
	}
	return nil
}

func (s *wasapiPlayback) getService(name string, iid *guid, out *uintptr) error {
	return wasapiError(name, call(s.client, audioGetService, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(out))))
}

func (s *wasapiPlayback) start() error {
	return wasapiError("Start", call(s.client, audioStart))
}

func (s *wasapiPlayback) stop() error {
	return wasapiError("Stop", call(s.client, audioStop))
}

func (s *wasapiPlayback) reset() error {
	return wasapiError("Reset", call(s.client, audioReset))
}

func (s *wasapiPlayback) status() (int, int, time.Duration, error) {
	var pending uint32
	if err := wasapiError("GetCurrentPadding", call(s.client, audioPadding, uintptr(unsafe.Pointer(&pending)))); err != nil {
		return 0, 0, 0, err
	}
	var position uint64
	if err := wasapiError("GetPosition", call(s.clock, clockGetPosition, uintptr(unsafe.Pointer(&position)), 0)); err != nil {
		return 0, 0, 0, err
	}
	played := time.Duration(float64(position) * float64(time.Second) / float64(s.frequency))
	return int(s.size - min(s.size, pending)), int(pending), played, nil
}

func (s *wasapiPlayback) write(pcm []byte, gain float64) error {
	frames := uintptr(len(pcm) / ffmpegBlockAlign)
	var data *byte
	if err := wasapiError("GetBuffer", call(s.render, renderGetBuffer, frames, uintptr(unsafe.Pointer(&data)))); err != nil {
		return err
	}
	var flags uintptr
	switch gain {
	case 0:
		const silent = 2
		flags = silent
	case 1:
		copy(unsafe.Slice(data, len(pcm)), pcm)
	default:
		dst := unsafe.Slice(data, len(pcm))
		for i := 0; i < len(pcm); i += 2 {
			sample := int16(binary.LittleEndian.Uint16(pcm[i:]))
			binary.LittleEndian.PutUint16(dst[i:], uint16(int16(float64(sample)*gain)))
		}
	}
	return wasapiError("ReleaseBuffer", call(s.render, renderReleaseBuffer, frames, flags))
}

func (s *wasapiPlayback) close() {
	if s.client != 0 {
		call(s.client, audioStop)
	}
	for _, object := range []uintptr{s.clock, s.render, s.client} {
		if object != 0 {
			call(object, comRelease)
		}
	}
	ffmpegCoUninitialize.Call()
	runtime.UnlockOSThread()
	<-ffmpegWASAPIOwner
}
