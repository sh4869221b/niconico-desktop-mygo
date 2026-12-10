//go:build windows && (amd64 || arm64)

package video

import (
	"strings"
	"testing"
	"time"
)

func TestFFmpegWASAPIEndpointClockAndClose(t *testing.T) {
	endpoint, err := openFFmpegWASAPI(t.Context())
	if err != nil {
		// Hosted Windows often exposes no render endpoint or audio service.
		for _, missing := range []string{"0x80070490", "0x80070426", "0x88890010"} {
			if strings.Contains(err.Error(), missing) {
				t.Skipf("Windows runner has no usable default render endpoint: %v", err)
			}
		}
		t.Fatal(err)
	}
	defer endpoint.close()
	space, _, _, err := endpoint.status()
	if err != nil || space <= 0 {
		t.Fatalf("endpoint has no writable space: %d, %v", space, err)
	}
	if err := endpoint.write(make([]byte, space*ffmpegBlockAlign), 0); err != nil {
		t.Fatal(err)
	}
	if err := endpoint.start(); err != nil {
		t.Fatal(err)
	}
	waitForFFmpeg(t, func() bool {
		_, _, played, err := endpoint.status()
		if err != nil {
			t.Fatal(err)
		}
		return played > time.Millisecond
	})
	if err := endpoint.stop(); err != nil {
		t.Fatal(err)
	}
}
