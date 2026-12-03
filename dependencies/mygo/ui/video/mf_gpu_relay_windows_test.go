//go:build amd64 && mygo_mfgpudiag && !mygo_measure58 && !mygo_measure60

package video

import (
	"strings"
	"testing"
)

func TestMFGPURelaySourceAdmission(t *testing.T) {
	part := "/" + strings.Repeat("A", 43) + "/Zml4dHVyZQ.m3u8"
	local := "http://127.0.0.1:4567" + part
	if !isMFGPURelay(local) {
		t.Fatal("ordinary loopback relay shape was refused")
	}
	for _, src := range []string{"https://example.invalid" + part, "http://localhost:4567" + part,
		"http://127.0.0.1:0" + part, "http://127.0.0.1:65536" + part, "http://127.0.0.1" + part,
		"http://x@127.0.0.1:4567" + part, "file:///C:/local.mp4", local + "?x", local + "#x",
		strings.Replace(local, "/Z", "/%5a", 1), strings.Replace(local, "/Z", "/a/Z", 1),
		strings.Replace(local, "/Z", "/!Z", 1)} {
		if isMFGPURelay(src) {
			t.Errorf("accepted out-of-scope source %q", src)
		}
	}
}
