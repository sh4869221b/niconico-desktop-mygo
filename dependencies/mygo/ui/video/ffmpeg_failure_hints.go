package video

import (
	"bytes"
	"strings"
)

// FFmpegFailureHints is a diagnostic stderr sink. It only returns fixed
// labels, never decoder output, URLs, process arguments, or media.
type FFmpegFailureHints struct {
	line      [2048]byte
	used      int
	truncated bool
	flags     uint32
}

var ffmpegHintRules = []struct {
	label string
	text  []string
}{
	{"http-access", []string{"http error", "server returned 4", "server returned 5", "403 forbidden", "401 unauthorized"}},
	{"http-transport", []string{"connection refused", "connection reset", "connection timed out", "could not resolve", "input/output error"}},
	{"input-policy", []string{"not in allowed_segment_extensions", "not in allowed_extensions", "not on whitelist", "invalid segment filename extension"}},
	{"segment-extension-mismatch", []string{"mismatches allowed extensions", "extension mismatch", "extension does not match"}},
	{"hls-fragment-open", []string{"failed to open segment", "error when loading first segment", "failed to open an initialization section", "error loading first segment", "failed to reload playlist"}},
	{"fmp4-init", []string{"moov atom not found", "tfhd is missing", "trun track id unknown", "could not find corresponding trex", "could not find corresponding track id"}},
	{"container-header", []string{"error reading header", "file ended prematurely", "partial file", "error parsing"}},
	{"codec-parameters", []string{"could not find codec parameters", "unspecified pixel format", "unsupported codec with id"}},
	{"container-data", []string{"invalid data found", "invalid data processing input"}},
	{"stream-selection", []string{"matches no streams", "does not contain any stream", "unable to map", "stream specifier"}},
	{"decoder", []string{"decoder not found", "error while decoding", "invalid nal unit", "failed to get a frame", "error submitting a packet", "no frame"}},
	{"timestamp", []string{"non-monoton", "invalid dts", "invalid pts", "timestamps are unset", "timestamp discontinuity"}},
	{"filters", []string{"impossible to convert between", "error reinitializing filters", "failed to configure output pad", "error while filtering", "error applying option"}},
	{"hardware", []string{"no device available for decoder", "hardware device setup failed", "device creation failed", "failed to get hw surface format"}},
	{"output", []string{"could not write header", "error writing trailer", "error initializing output stream", "error submitting a packet to the muxer", "broken pipe"}},
	{"missing-option", []string{"unrecognized option", "option not found", "unknown input format", "requested output format"}},
}

func (h *FFmpegFailureHints) Write(data []byte) (int, error) {
	size := len(data)
	for len(data) != 0 {
		end := bytes.IndexByte(data, '\n')
		part := data
		if end >= 0 {
			part, data = data[:end], data[end+1:]
		} else {
			data = nil
		}
		if len(part) > len(h.line)-h.used {
			h.truncated = true
		}
		if !h.truncated {
			h.used += copy(h.line[h.used:], part)
		}
		if end >= 0 {
			h.finishLine()
		}
	}
	return size, nil
}

func (h *FFmpegFailureHints) finishLine() {
	if !h.truncated && h.used != 0 {
		line := strings.ToLower(string(h.line[:h.used]))
		for i, rule := range ffmpegHintRules {
			for _, pattern := range rule.text {
				if strings.Contains(line, pattern) {
					h.flags |= 1 << i
					break
				}
			}
		}
	}
	h.used, h.truncated = 0, false
}

func (h *FFmpegFailureHints) Categories() string {
	if h == nil {
		return "unclassified"
	}
	h.finishLine()
	var labels []string
	for i, rule := range ffmpegHintRules {
		if h.flags&(1<<i) != 0 {
			labels = append(labels, rule.label)
		}
	}
	if len(labels) == 0 {
		return "unclassified"
	}
	return strings.Join(labels, ".")
}
