//go:build linux || (windows && (amd64 || arm64))

package video

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"time"

	"github.com/egoist/mygo/internal/media"
	"github.com/egoist/mygo/internal/scene"
)

const (
	ffmpegSampleRate   = 48000
	ffmpegBlockAlign   = 4 // stereo signed 16-bit PCM
	ffmpegPCMMaxPacket = 65536
)

var errFFmpegAVI = errors.New("FFmpeg returned an unexpected AVI stream")

// FFmpeg writes an unseekable AVI with a finite hdrl and an open-ended movi
// list. Its filters lay out constant-rate video and continuous PCM on the
// same zero-based timeline. Chunk counts recover their times without a
// second input or a timestamp log.
type ffmpegAVI struct {
	r              *bufio.Reader
	width, height  int
	scale, rate    uint32
	audio, flipped bool
	nv12           bool
	matrix         scene.YUVMatrix
	stats          *FFmpegFixtureCounters
	frame          int64
}

type ffmpegFrame struct {
	at      time.Duration
	picture media.Picture
}

type ffmpegPacket struct {
	frame *ffmpegFrame
	pcm   []byte
}

func openFFmpegAVI(input io.Reader) (*ffmpegAVI, error) {
	r := bufio.NewReader(input)
	var riff [12]byte
	if _, err := io.ReadFull(r, riff[:]); err != nil {
		return nil, err
	}
	if string(riff[:4]) != "RIFF" || string(riff[8:]) != "AVI " {
		return nil, errFFmpegAVI
	}
	a := &ffmpegAVI{r: r}
	for {
		kind, size, err := readAVIChunk(r)
		if err != nil {
			return nil, err
		}
		if kind == "LIST" && size >= 4 {
			var tag [4]byte
			if _, err := io.ReadFull(r, tag[:]); err != nil {
				return nil, err
			}
			size -= 4
			switch string(tag[:]) {
			case "movi":
				if a.width == 0 {
					return nil, errFFmpegAVI
				}
				return a, nil
			case "hdrl":
				if size > 65536 {
					return nil, errFFmpegAVI
				}
				header := make([]byte, size)
				if _, err := io.ReadFull(r, header); err != nil {
					return nil, err
				}
				if err := a.readHeader(header); err != nil {
					return nil, err
				}
				size = 0
			}
		}
		if size > 65536 {
			return nil, errFFmpegAVI
		}
		if _, err := io.CopyN(io.Discard, r, int64(size+size%2)); err != nil {
			return nil, err
		}
	}
}

func readAVIChunk(r io.Reader) (string, uint32, error) {
	var head [8]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return "", 0, err
	}
	return string(head[:4]), binary.LittleEndian.Uint32(head[4:]), nil
}

func walkAVI(data []byte, visit func(string, []byte) error) error {
	for len(data) >= 8 {
		size := binary.LittleEndian.Uint32(data[4:])
		end := 8 + int64(size)
		next := end + int64(size%2)
		if next > int64(len(data)) {
			return errFFmpegAVI
		}
		if err := visit(string(data[:4]), data[8:end]); err != nil {
			return err
		}
		data = data[next:]
	}
	if len(data) != 0 {
		return errFFmpegAVI
	}
	return nil
}

func (a *ffmpegAVI) readHeader(header []byte) error {
	stream := 0
	return walkAVI(header, func(kind string, body []byte) error {
		if kind != "LIST" || len(body) < 4 || string(body[:4]) != "strl" {
			return nil
		}
		var desc, format []byte
		if err := walkAVI(body[4:], func(kind string, body []byte) error {
			switch kind {
			case "strh":
				desc = body
			case "strf":
				format = body
			}
			return nil
		}); err != nil {
			return err
		}
		defer func() { stream++ }()
		le := binary.LittleEndian
		switch {
		case stream == 0 && len(desc) >= 32 && string(desc[:4]) == "vids" && len(format) >= 40:
			a.scale, a.rate = le.Uint32(desc[20:]), le.Uint32(desc[24:])
			w, h := int(int32(le.Uint32(format[4:]))), int(int32(le.Uint32(format[8:])))
			a.nv12 = string(desc[4:8]) == "NV12" && string(format[16:20]) == "NV12" && le.Uint16(format[14:]) == 12
			if a.nv12 && (w%2 != 0 || h%2 != 0 || h < 0) {
				return errFFmpegAVI
			}
			a.flipped = !a.nv12 && h > 0
			if h < 0 {
				h = -h
			}
			if w <= 0 || h <= 0 || w > 4096 || h > 4096 || w*h > 4096*2160 || a.scale == 0 ||
				a.rate == 0 || uint64(a.rate) > 1000*uint64(a.scale) ||
				(!a.nv12 && (le.Uint16(format[14:]) != 32 || le.Uint32(format[16:]) != 0)) {
				return errFFmpegAVI
			}
			a.width, a.height = w, h
		case stream == 1 && len(desc) >= 4 && string(desc[:4]) == "auds" && len(format) >= 16:
			if le.Uint16(format) != 1 || le.Uint16(format[2:]) != 2 || le.Uint32(format[4:]) != ffmpegSampleRate ||
				le.Uint16(format[12:]) != ffmpegBlockAlign || le.Uint16(format[14:]) != 16 {
				return errFFmpegAVI
			}
			a.audio = true
		default:
			return errFFmpegAVI
		}
		return nil
	})
}

func (a *ffmpegAVI) interval() time.Duration {
	return time.Duration(float64(time.Second) * float64(a.scale) / float64(a.rate))
}

func (a *ffmpegAVI) packet() (ffmpegPacket, error) {
	for {
		kind, size, err := readAVIChunk(a.r)
		if err != nil {
			return ffmpegPacket{}, err
		}
		switch kind {
		case "00dc", "00db":
			expectedSize := a.width * a.height * 4
			if a.nv12 {
				expectedSize = a.width * a.height * 3 / 2
			}
			if int(size) != expectedSize {
				return ffmpegPacket{}, errFFmpegAVI
			}
			pixels, err := a.read(size)
			if err != nil {
				return ffmpegPacket{}, err
			}
			if a.stats != nil {
				a.stats.frames.Add(1)
				a.stats.bytes.Add(int64(size))
			}
			frame := &ffmpegFrame{
				at:      time.Duration(float64(a.frame) * float64(time.Second) * float64(a.scale) / float64(a.rate)),
				picture: a.picture(pixels),
			}
			a.frame++
			return ffmpegPacket{frame: frame}, nil
		case "01wb":
			if !a.audio || size == 0 || size > ffmpegPCMMaxPacket || size%ffmpegBlockAlign != 0 {
				return ffmpegPacket{}, errFFmpegAVI
			}
			pcm, err := a.read(size)
			return ffmpegPacket{pcm: pcm}, err
		default:
			if size > 65536 {
				return ffmpegPacket{}, errFFmpegAVI
			}
			if _, err := io.CopyN(io.Discard, a.r, int64(size+size%2)); err != nil {
				return ffmpegPacket{}, err
			}
		}
	}
}

func (a *ffmpegAVI) picture(pixels []byte) media.Picture {
	w, h, stats := a.width, a.height, a.stats
	pic := media.Picture{W: w, H: h}
	if a.nv12 {
		luma := w * h
		s := &scene.Surface{Format: scene.SurfaceNV12, Matrix: a.matrix, Planes: [2]scene.Plane{
			{Pix: pixels[:luma:luma], Stride: w}, {Pix: pixels[luma:], Stride: w},
		}}
		pic.Surface = s
		pic.RGBA = func(dst []byte) []byte {
			if stats != nil {
				start := time.Now()
				defer func() {
					stats.converts.Add(1)
					stats.convertNS.Add(time.Since(start).Nanoseconds())
				}()
			}
			return s.RGBA(dst, w, h)
		}
		return pic
	}
	if stats != nil {
		start := time.Now()
		a.rgba(pixels)
		stats.converts.Add(1)
		stats.convertNS.Add(time.Since(start).Nanoseconds())
	} else {
		a.rgba(pixels)
	}
	pic.RGBA = func(dst []byte) []byte {
		if cap(dst) < len(pixels) {
			dst = make([]byte, len(pixels))
		} else {
			dst = dst[:len(pixels)]
		}
		copy(dst, pixels)
		if stats != nil {
			stats.rgbaCopyBytes.Add(int64(len(pixels)))
		}
		return dst
	}
	return pic
}

func (a *ffmpegAVI) read(size uint32) ([]byte, error) {
	p := make([]byte, size)
	_, err := io.ReadFull(a.r, p)
	return p, err
}

func (a *ffmpegAVI) rgba(p []byte) {
	if a.flipped {
		stride := a.width * 4
		for top, bottom := 0, len(p)-stride; top < bottom; top, bottom = top+stride, bottom-stride {
			for i := range stride {
				p[top+i], p[bottom+i] = p[bottom+i], p[top+i]
			}
		}
	}
	for i := 0; i < len(p); i += 4 {
		p[i], p[i+2], p[i+3] = p[i+2], p[i], 255
	}
}
