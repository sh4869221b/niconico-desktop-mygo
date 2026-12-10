//go:build linux || (windows && (amd64 || arm64))

package video

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

var errFFmpegGPUNeeded = errors.New("D3D11VA 必須: ハードウェア復号面を確認できませんでした。")

type ffmpegGPUDiagnostic struct {
	ordinal                      uint32
	vendor, device               uint32
	verified                     func(time.Duration)
	proofAll, trimBeforeReadback bool
}

func (g *ffmpegGPUDiagnostic) decoderArgs(args []string, trim, filter string) ([]string, string) {
	const show = "showinfo@mygo_hw=checksum=0"
	filter = "hwdownload,format=nv12," + filter
	if g.proofAll {
		filter = show + "," + filter
	} else {
		// split shares frame references. The proof arm ends after one frame,
		// while hwdownload in the playback arm still requires hardware frames.
		filter = "split=2[proof][playback];[proof]trim=end_frame=1," + show + ",nullsink;[playback]" + filter
	}
	if trim != "" {
		// trim only tests frame timestamps. The retained pictures stay on
		// D3D11, and the first retained picture must still prove that format.
		filter = trim + "," + filter
	}
	return append(args, "-init_hw_device", "d3d11va=mygo:"+strconv.FormatUint(uint64(g.ordinal), 10),
		"-hwaccel:v:0", "d3d11va", "-hwaccel_device:v:0", "mygo", "-hwaccel_output_format:v:0", "d3d11",
		"-c:v:0", "h264"), filter
}

type ffmpegGPUTrace struct {
	expected                 string
	firstPTSTime             string
	firstPTS                 time.Duration
	firstPTSValid            bool
	timeBaseNum, timeBaseDen int64
	adapter, frame           bool
	proven                   chan struct{}
	line                     []byte
	oversize                 bool
}

func newFFmpegGPUTrace(g *ffmpegGPUDiagnostic) *ffmpegGPUTrace {
	return &ffmpegGPUTrace{
		expected: fmt.Sprintf("Using device %04x:%04x (", g.vendor, g.device),
		proven:   make(chan struct{}), line: make([]byte, 0, 4096),
	}
}

// Keep stderr out of application logs. The only data that survives the
// pipe are two exact observations: the configured adapter and a d3d11 frame.
func (s *ffmpegGPUTrace) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		end := bytes.IndexByte(p, '\n')
		rest := p
		if end >= 0 {
			rest, p = p[:end], p[end+1:]
		} else {
			p = nil
		}
		if !s.oversize && len(s.line)+len(rest) <= cap(s.line) {
			s.line = append(s.line, rest...)
		} else {
			s.oversize = true
		}
		if end >= 0 {
			if !s.oversize {
				s.inspect(string(s.line))
			}
			s.line, s.oversize = s.line[:0], false
		}
	}
	return n, nil
}

func (s *ffmpegGPUTrace) inspect(line string) {
	if s.adapter && s.frame {
		return
	}
	prefix, rest, ok := strings.Cut(line, "] ")
	if !ok {
		return
	}
	if strings.HasPrefix(prefix, "[AVHWDeviceContext @ ") && strings.HasPrefix(rest, s.expected) {
		s.adapter = true
	}
	if !s.frame && strings.HasPrefix(prefix, "[showinfo@mygo_hw @ ") {
		s.inspectShowinfo(rest)
	}
	if s.adapter && s.frame {
		close(s.proven)
	}
}

func (s *ffmpegGPUTrace) inspectShowinfo(rest string) {
	if config, ok := strings.CutPrefix(rest, "config in time_base: "); ok {
		base, _, _ := strings.Cut(config, ",")
		num, den, slash := strings.Cut(base, "/")
		n, ne := strconv.ParseInt(num, 10, 32)
		d, de := strconv.ParseInt(den, 10, 32)
		if slash && ne == nil && de == nil && n > 0 && d > 0 {
			s.timeBaseNum, s.timeBaseDen = n, d
		}
		return
	}
	if strings.HasPrefix(rest, "n:") {
		var ptsTime string
		hardware := false
		for _, field := range strings.Fields(rest) {
			if field == "fmt:d3d11" {
				hardware = true
			}
			if value, ok := strings.CutPrefix(field, "pts_time:"); ok {
				if parsed, err := strconv.ParseFloat(value, 64); err == nil && parsed >= -86400 && parsed <= 86400 {
					ptsTime = value
				}
			}
		}
		if hardware {
			s.frame, s.firstPTSTime = true, ptsTime
			_, rawPTS, _ := strings.Cut(rest, "pts:")
			fields := strings.Fields(rawPTS)
			if len(fields) > 0 && s.timeBaseDen > 0 {
				ticks, err := strconv.ParseInt(fields[0], 10, 64)
				seconds := float64(ticks) * float64(s.timeBaseNum) / float64(s.timeBaseDen)
				if err == nil && seconds >= -86400 && seconds <= 86400 {
					s.firstPTS, s.firstPTSValid = time.Duration(seconds*float64(time.Second)), true
				}
			}
		}
	}
}

func (s *ffmpegGPUTrace) confirm(ctx context.Context) error {
	// Looks at stderr after the AVI header, whose production requires
	// filter negotiation. The diagnostic can never supply an unproven frame.
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	select {
	case <-s.proven:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return errFFmpegGPUNeeded
	}
}
