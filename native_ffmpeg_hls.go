package main

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
)

var (
	errFFmpegPlaylist  = errors.New("unsupported FFmpeg HLS playlist")
	ffmpegHLSAttribute = regexp.MustCompile(`^([A-Z0-9-]+)=("[^"]*"|[^",[:space:]]+)(,|$)`)
)

// FFmpeg only consumes the VOD HLS syntax accepted here. Rebuild each URI
// attribute instead of forwarding unknown tags or relying on FFmpeg and the
// relay to parse ambiguous attributes in the same way.
func rewriteFFmpegHLS(body string, base *url.URL, route func(*url.URL) string) (string, error) {
	lines := strings.Split(body, "\n")
	if len(lines) == 0 || strings.TrimSuffix(lines[0], "\r") != "#EXTM3U" {
		return "", errFFmpegPlaylist
	}
	var result strings.Builder
	result.WriteString("#EXTM3U\n")
	resolve := func(ref string) (string, error) {
		u, err := base.Parse(ref)
		if err == nil && deliveryURL(u) {
			if local := route(u); local != "" {
				return local, nil
			}
		}
		return "", errFFmpegPlaylist
	}
	master, ended := false, false
	for _, line := range lines[1:] {
		line = strings.TrimSpace(line)
		tag, value, _ := strings.Cut(line, ":")
		var err error
		switch tag {
		case "#EXT-X-STREAM-INF", "#EXT-X-MEDIA", "#EXT-X-I-FRAME-STREAM-INF":
			master = true
			value, err = rewriteFFmpegHLSAttributes(value, resolve)
			line = tag + ":" + value
		case "#EXT-X-KEY", "#EXT-X-MAP", "#EXT-X-SESSION-KEY", "#EXT-X-START":
			value, err = rewriteFFmpegHLSAttributes(value, resolve)
			line = tag + ":" + value
		case "#EXTINF":
			seconds, _, _ := strings.Cut(value, ",")
			line = tag + ":" + seconds + ","
		case "#EXT-X-ENDLIST":
			ended = true
		case "#EXT-X-VERSION", "#EXT-X-TARGETDURATION", "#EXT-X-MEDIA-SEQUENCE",
			"#EXT-X-DISCONTINUITY-SEQUENCE", "#EXT-X-DISCONTINUITY", "#EXT-X-BYTERANGE",
			"#EXT-X-PROGRAM-DATE-TIME", "#EXT-X-INDEPENDENT-SEGMENTS", "#EXT-X-PLAYLIST-TYPE", "#EXT-X-GAP":
			// These tags carry no resource address.
		default:
			switch {
			case strings.HasPrefix(line, "#EXT"):
				return "", errFFmpegPlaylist
			case line == "" || strings.HasPrefix(line, "#"):
				continue
			default:
				line, err = resolve(line)
			}
		}
		if err != nil {
			return "", err
		}
		result.WriteString(line)
		result.WriteByte('\n')
	}
	if !master && !ended {
		return "", errFFmpegPlaylist
	}
	return result.String(), nil
}

func rewriteFFmpegHLSAttributes(input string, resolve func(string) (string, error)) (string, error) {
	var attributes []string
	seen := make(map[string]bool)
	for input != "" {
		match := ffmpegHLSAttribute.FindStringSubmatch(input)
		if match == nil || seen[match[1]] {
			return "", errFFmpegPlaylist
		}
		name, value := match[1], match[2]
		seen[name] = true
		if name == "URI" {
			ref, quoted := strings.CutPrefix(value, `"`)
			if !quoted || ref == `"` {
				return "", errFFmpegPlaylist
			}
			local, err := resolve(strings.TrimSuffix(ref, `"`))
			if err != nil {
				return "", err
			}
			value = `"` + local + `"`
		}
		attributes = append(attributes, name+"="+value)
		input = input[len(match[0]):]
	}
	if len(attributes) == 0 {
		return "", errFFmpegPlaylist
	}
	return strings.Join(attributes, ","), nil
}
