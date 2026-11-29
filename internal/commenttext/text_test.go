package commenttext

import (
	"strings"
	"testing"
)

func TestDanmakuPreservesCommentArt(t *testing.T) {
	if got := Overlay("　歌詞  A\r\n  B\tC\x00"); got != "　歌詞  A\n  B　C" {
		t.Fatalf("%q", got)
	}
	if got := Overlay("\x00　"); got != "" {
		t.Fatalf("control-only: %q", got)
	}
	if got := Overlay(strings.Repeat("歌", 500)); len([]rune(got)) != 240 {
		t.Fatalf("unbounded body: %d", len([]rune(got)))
	}
	if got := Overlay(strings.Repeat("a\n", 30)); strings.Count(got, "\n") != 11 {
		t.Fatalf("unbounded lines: %d", strings.Count(got, "\n"))
	}
}

func TestListText(t *testing.T) {
	if got := List(strings.Repeat("字", 5000)); len([]rune(got)) != 4097 || !strings.HasSuffix(got, "…") {
		t.Fatal("list truncation was silent or unbounded")
	}
	if got := List("a\r\nb\x00\t終端"); got != "a\nb　終端" {
		t.Fatalf("unsafe or broken list text: %q", got)
	}
}

func TestListTruncationMarker(t *testing.T) {
	full := strings.Repeat("字", 4096)
	if got := List(full + "\x00"); got != full {
		t.Fatal("discarded controls should not mark the text as truncated")
	}
	lines := strings.Repeat("行\n", 63) + "末尾"
	if got := List(lines + "\r\n次"); got != lines+"…" {
		t.Fatal("missing truncation marker at the line limit")
	}
}
