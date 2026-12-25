package delivery

import (
	"errors"
	"net/url"
	"path"
	"regexp"
	"strings"
)

// Host is the only permitted initial playlist and delivery cookie host.
const Host = "delivery.domand.nicovideo.jp"

// Allowed checks every resolved playlist reference. The asset host serves
// only CMAF audio and video fragments, without the delivery cookie.
func Allowed(u *url.URL) bool {
	if u == nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || u.Opaque != "" ||
		!strings.HasPrefix(u.Path, "/") || strings.HasPrefix(u.Path, "//") || strings.Contains(u.Path, "\\") {
		return false
	}
	switch u.Host {
	case Host:
		return true
	case "asset.domand.nicovideo.jp":
		ext := path.Ext(u.Path)
		return ext == ".cmfa" || ext == ".cmfv"
	default:
		return false
	}
}

// Extension classifies the initial URL as a playlist even when the service
// omits its extension. Both local routing and range handling use this rule.
func Extension(resourcePath string, initial bool) string {
	ext := path.Ext(resourcePath)
	if initial || strings.EqualFold(ext, ".m3u8") {
		return ".m3u8"
	}
	switch ext {
	case ".mp4", ".m4s", ".ts", ".aac", ".cmfa", ".cmfv", ".key":
		return ext
	default:
		return ".bin"
	}
}

var hlsURI = regexp.MustCompile(`\bURI="([^"]+)"`)

// RewritePlaylist resolves each media line and URI attribute against base.
// route receives validated upstream addresses and supplies local URLs.
func RewritePlaylist(body string, base *url.URL, route func(*url.URL) string) (string, error) {
	if !strings.HasPrefix(body, "#EXTM3U") {
		return "", errors.New("not an HLS playlist")
	}
	lines := strings.Split(body, "\n")
	resolve := func(ref string) (string, error) {
		u, err := base.Parse(ref)
		if err != nil || !Allowed(u) {
			return "", errors.New("unsupported HLS playlist address")
		}
		return route(u), nil
	}
	for i, line := range lines {
		line = strings.TrimSpace(line)
		var err error
		switch {
		case strings.HasPrefix(line, "#EXT-X-DEFINE:") || strings.HasPrefix(line, "#EXT-X-CONTENT-STEERING:"):
			return "", errors.New("unsupported HLS indirection")
		case strings.HasPrefix(line, "#"):
			if !strings.Contains(line, `URI="`) {
				break
			}
			// URI attributes include alternate audio, init segments, and HLS keys.
			line = hlsURI.ReplaceAllStringFunc(line, func(s string) string {
				if err != nil {
					return ""
				}
				var u string
				u, err = resolve(s[5 : len(s)-1])
				return "URI=\"" + u + "\""
			})
		case line != "":
			line, err = resolve(line)
		}
		if err != nil {
			return "", err
		}
		lines[i] = line
	}
	return strings.Join(lines, "\n"), nil
}
