// Package nicourl validates and builds Niconico navigation URLs.
package nicourl

import (
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Home is the desktop site used for navigation.
const Home = "https://www.nicovideo.jp/"

var videoID = regexp.MustCompile("(?i)^(sm|nm|so)[0-9]+$")
var shortPath = regexp.MustCompile("(?i)^/?(watch/((sm|nm|so)?[0-9]+)|mylist/[0-9]+|series/[0-9]+|user/[0-9]+(/video|/(mylist|series)(/[0-9]+)?)?)$")
var schemePrefix = regexp.MustCompile("(?i)^[a-z][a-z0-9+.-]*:")
var pathPunctuation = strings.NewReplacer("+", "%2B", ":", "%3A", "@", "%40", "=", "%3D", "$", "%24", "&", "%26")

// ParseNavigation returns the allowed HTTPS navigation URL, or nil.
func ParseNavigation(raw string) *url.URL {
	if len(raw) > 8192 || strings.Contains(raw, "\\") || strings.ContainsFunc(raw, unicode.IsControl) {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Opaque != "" || u.User != nil {
		return nil
	}
	// Allow the explicit default port, but never an empty or non-default port.
	host := strings.TrimSuffix(u.Host, ":443")
	if IsVideoHost(host) {
		return u
	}
	switch strings.ToLower(host) {
	case "ch.nicovideo.jp", "account.nicovideo.jp", "nico.ms":
		return u
	}
	return nil
}

// ParsePopup accepts the same destinations as ordinary navigation. Only the
// account host may open a page without an explicit user gesture.
func ParsePopup(raw string, userInitiated bool) *url.URL {
	u := ParseNavigation(raw)
	if u == nil || !userInitiated && !strings.EqualFold(u.Hostname(), "account.nicovideo.jp") {
		return nil
	}
	return u
}

// Thumbnail returns an HTTPS URL for the two supported catalog image CDNs.
// Normalize old HTTP links in API results, preserving the path and query.
func Thumbnail(raw string) string {
	if raw == "" || len(raw) > 2048 {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Opaque != "" || u.Fragment != "" ||
		(u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	switch u.Host {
	case "nicovideo.cdn.nimg.jp":
		if !strings.HasPrefix(u.Path, "/thumbnails/") {
			return ""
		}
	case "img.cdn.nimg.jp":
		if !strings.HasPrefix(u.Path, "/s/nicovideo/thumbnails/") {
			return ""
		}
	default:
		return ""
	}
	u.Scheme = "https"
	return u.String()
}

// IsVideoHost reports whether host serves video pages on the main or mobile site.
func IsVideoHost(host string) bool {
	switch strings.ToLower(host) {
	case "nicovideo.jp", "www.nicovideo.jp", "sp.nicovideo.jp", "video.nicovideo.jp":
		return true
	}
	return false
}

// ValidSearchTerm checks a keyword or tag without building the destination URL.
func ValidSearchTerm(query string) bool {
	return strings.TrimSpace(query) != "" && query != "." && query != ".." && utf8.RuneCountInString(query) <= 500 &&
		!strings.ContainsFunc(query, unicode.IsControl)
}

// Search builds a search URL while preserving the exact term.
func Search(query string, byTag bool) string {
	if !ValidSearchTerm(query) {
		return ""
	}
	mode := "search"
	if byTag {
		mode = "tag"
	}
	return Home + mode + "/" + pathPunctuation.Replace(url.PathEscape(query))
}

// Resolve turns search-box input into a navigation target.
func Resolve(input string, byTag bool) string {
	input = strings.TrimSpace(input)
	if input == "" || utf8.RuneCountInString(input) > 500 || strings.HasPrefix(input, "//") {
		return ""
	}
	if byTag {
		if strings.Contains(input, "://") {
			return ""
		}
		return Search(input, true)
	}
	if u := ParseNavigation(input); u != nil {
		return u.String()
	}
	if strings.Contains(input, "://") {
		return ""
	}
	lower := strings.ToLower(input)
	for _, prefix := range []string{"nico.ms/", "nicovideo.jp/", "www.nicovideo.jp/", "sp.nicovideo.jp/"} {
		if strings.HasPrefix(lower, prefix) {
			return Resolve("https://"+input, false)
		}
	}
	if schemePrefix.MatchString(input) {
		return ""
	}
	if target := ExpandShortPath(input); target != "" {
		return target
	}
	return Search(input, false)
}

// ExpandShortPath expands a bare video ID or a supported site-relative resource path.
func ExpandShortPath(input string) string {
	if IsVideoID(input) {
		return Home + "watch/" + strings.ToLower(input)
	}
	if path := NormalizeResourcePath(input); path != "" {
		return Home + path
	}
	return ""
}

// IsVideoID reports whether input is a prefixed Niconico video ID.
func IsVideoID(input string) bool { return videoID.MatchString(input) }

// NormalizeResourcePath returns a supported path in desktop form, without a leading slash.
func NormalizeResourcePath(input string) string {
	if !shortPath.MatchString(input) {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(input), "/")
}
