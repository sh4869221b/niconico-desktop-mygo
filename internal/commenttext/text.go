// Package commenttext formats video comments for the reading list and danmaku overlay.
package commenttext

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// List marks truncated comments so the reading list can distinguish them from complete text.
func List(body string) string { return format(body, 4096, 64, true) }

// Overlay preserves comment-art spacing within the smaller drawing limits.
func Overlay(body string) string {
	if strings.TrimSpace(body) == "" {
		return ""
	}
	return format(body, 240, 12, false)
}

func format(body string, maxRunes, maxLines int, markTruncated bool) string {
	// A short, unchanged body can be used by both surfaces. The byte
	// limit also bounds the rune count and the cost before the slow path.
	if len(body) <= min(maxRunes, 256) && shortBodyUnchanged(body, maxLines) {
		if strings.TrimSpace(body) == "" {
			return ""
		}
		return body
	}
	body = strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\r", "\n")
	var text strings.Builder
	lines, runes := 1, 0
	for _, r := range body {
		if r == '\t' {
			r = '　'
		}
		if runes == maxRunes || r == '\n' && lines == maxLines {
			if !markTruncated {
				break
			}
			// Discarded controls alone do not truncate the reading list.
			if r == '\n' || !unicode.IsControl(r) {
				return strings.TrimRight(text.String(), "\n") + "…"
			}
			continue
		}
		if r == '\n' {
			lines++
		} else if unicode.IsControl(r) {
			continue
		}
		if runes == 0 {
			text.Grow(min(len(body), maxRunes))
		}
		text.WriteRune(r)
		runes++
	}
	if strings.TrimSpace(text.String()) == "" {
		return ""
	}
	return text.String()
}

func shortBodyUnchanged(body string, maxLines int) bool {
	lines := 1
	for _, r := range body {
		if r == '\n' {
			lines++
			if lines > maxLines {
				return false
			}
		} else if r == utf8.RuneError || unicode.IsControl(r) {
			// Let the formatter replace invalid UTF-8 and normalize controls.
			return false
		}
	}
	return true
}
