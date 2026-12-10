package video

import (
	"strings"
	"testing"
)

func TestFFmpegFailureHintsRetainOnlyLabels(t *testing.T) {
	var sink FFmpegFailureHints
	_, _ = sink.Write([]byte("URL http://private.invalid/path?signed=DO-NOT-LOG is not in allowed_"))
	_, _ = sink.Write([]byte("segment_extensions\n HTTP error 403 Forbidden\n"))
	_, _ = sink.Write([]byte(strings.Repeat("x", 3000) + " failed to get a frame\n"))
	_, _ = sink.Write([]byte("detected format mov extension mp4 mismatches allowed extensions in url secret\n"))
	_, _ = sink.Write([]byte("Impossible to convert between the formats"))
	if got := sink.Categories(); got != "http-access.input-policy.segment-extension-mismatch.filters" {
		t.Fatalf("unexpected diagnostic labels: %q", got)
	}
}
