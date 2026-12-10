package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/video"
)

type guestTraffic struct {
	requests, mediaRequests, mediaBytes atomic.Int64
}

type guestTotals struct{ requests, mediaRequests, mediaBytes int64 }

func (c *guestTraffic) totals() guestTotals {
	return guestTotals{c.requests.Load(), c.mediaRequests.Load(), c.mediaBytes.Load()}
}

func (t guestTotals) since(prior guestTotals) guestTotals {
	return guestTotals{t.requests - prior.requests, t.mediaRequests - prior.mediaRequests, t.mediaBytes - prior.mediaBytes}
}

func (t guestTotals) String() string {
	return fmt.Sprintf("upstream_requests=%d media_get_requests=%d media_body_bytes=%d", t.requests, t.mediaRequests, t.mediaBytes)
}

type guestCountBody struct {
	io.ReadCloser
	count *atomic.Int64
}

func (b guestCountBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.count.Add(int64(n))
	return n, err
}

// Install before the player can issue its first relay request. No URL, query,
// status headers, or body data are retained by the counter.
func (c *guestTraffic) watch(relay *hlsRelay) {
	transport := relay.client.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	relay.client.Transport = streamTransportFunc(func(r *http.Request) (*http.Response, error) {
		c.requests.Add(1)
		media := r.Method == http.MethodGet && guestMediaURL(r.URL)
		if media {
			c.mediaRequests.Add(1)
		}
		res, err := transport.RoundTrip(r)
		if err == nil && media && (res.StatusCode == http.StatusOK || res.StatusCode == http.StatusPartialContent) {
			res.Body = guestCountBody{res.Body, &c.mediaBytes}
		}
		return res, err
	})
}

func guestMediaURL(u *url.URL) bool {
	switch strings.ToLower(path.Ext(u.Path)) {
	case ".cmfa", ".cmfv", ".mp4", ".m4s", ".ts", ".aac":
		return true
	default:
		return false
	}
}

func resolveGuestFixture(ctx context.Context, route screenRoute, q streamQuality) (nativeSource, string, *hlsRelay, error) {
	// Keep even the MF control on the opaque loopback relay in this test.
	// Passing nil uses the application's existing anonymous watch endpoint.
	return resolveNativeRelay(ctx, route, nil, q, true)
}

func guestTrackKey(w watchData, q streamQuality) string {
	d := w.Media.Domand
	tracks := qualityOutputs(d.Videos, d.Audios, q)
	if len(tracks) != 1 {
		return "unknown"
	}
	sum := sha256.Sum256([]byte(tracks[0][0] + "\x00" + tracks[0][1]))
	return hex.EncodeToString(sum[:8])
}

// The underlying app has fixed, localized protocol errors. Only a numeric
// status from its explicit HTTP-error shape crosses the guest fixture log.
func guestHTTPError(err error) string {
	if err != nil {
		_, after, ok := strings.Cut(err.Error(), "(HTTP ")
		if status, tail, found := strings.Cut(after, ")"); ok && found && tail == "" {
			if code, parseErr := strconv.Atoi(status); parseErr == nil && code >= 300 && code <= 599 {
				return strconv.Itoa(code)
			}
		}
	}
	return "unavailable"
}

func TestGuestRelayCountsReadMediaBytesOnly(t *testing.T) {
	c := new(guestTraffic)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	const mediaBytes = "abcdef"
	local, relay, err := startHLSRelay(ctx, nativeSource{playlist: "https://" + deliveryHost + "/x.m3u8?private=token"}, true)
	if err != nil {
		t.Fatal(err)
	}
	relay.client.Transport = streamTransportFunc(func(r *http.Request) (*http.Response, error) {
		var body string
		code := http.StatusOK
		switch r.URL.Path {
		case "/x.m3u8":
			body = "#EXTM3U\n#EXTINF:2,\nhttps://asset.domand.nicovideo.jp/seg.cmfv?s=private\n#EXT-X-ENDLIST\n"
		case "/seg.cmfv":
			if r.Header.Get("Range") != "bytes=2-7" {
				return nil, errors.New("missing range")
			}
			body, code = mediaBytes, http.StatusPartialContent
		default:
			return nil, errors.New("unexpected fixture resource")
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	c.watch(relay)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, local, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	playlist, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil || strings.Contains(string(playlist), "private") {
		t.Fatal("relay did not produce an opaque playlist")
	}
	var media string
	for _, line := range strings.Split(string(playlist), "\n") {
		if strings.HasPrefix(line, "http://127.0.0.1:") {
			media = line
		}
	}
	start := c.totals()
	if start != (guestTotals{requests: 1}) {
		t.Fatalf("playlist affected media totals: %s", start)
	}
	req, err = http.NewRequestWithContext(ctx, http.MethodGet, media, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Range", "bytes=2-7")
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	received, err := io.Copy(io.Discard, res.Body)
	res.Body.Close()
	if err != nil || res.StatusCode != http.StatusPartialContent || received != int64(len(mediaBytes)) ||
		c.totals().since(start) != (guestTotals{1, 1, int64(len(mediaBytes))}) {
		t.Fatalf("wrong range accounting: status=%d read=%d totals=%s", res.StatusCode, received, c.totals())
	}
}

func TestGuestPublicPreflight(t *testing.T) {
	id := os.Getenv("MYGO_GUEST_PREFLIGHT_ID")
	if id == "" {
		t.Skip("optional live guest check")
	}
	if !watchSegment.MatchString(id) {
		t.Fatal("invalid public video ID")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	source, local, _, err := resolveGuestFixture(ctx, routeFor(home+"watch/"+id), qualityEconomy)
	if err != nil {
		t.Fatalf("guest authorization unavailable; status=%s", guestHTTPError(err))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, local, nil)
	if err != nil {
		t.Fatal("loopback request initialization failed")
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal("loopback guest playlist unavailable")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("guest playlist unavailable; status=%d", res.StatusCode)
	}
	t.Logf("guest manifest accepted; representation=%s", guestTrackKey(source.watch, qualityEconomy))
	if exe := os.Getenv("MYGO_GUEST_PREFLIGHT_FFMPEG"); exe != "" {
		// Decode a bounded prefix into FFmpeg's null sink. No media or raw
		// subprocess output leaves the guest test.
		cmd := exec.CommandContext(ctx, exe, "-v", "error", "-nostdin", "-xerror",
			"-protocol_whitelist", "http,tcp,crypto", "-f", "hls", "-i", local,
			"-map", "0:v:0", "-map", "0:a:0", "-t", "0.4", "-f", "null", "-")
		var hints video.FFmpegFailureHints
		cmd.Stderr = &hints
		if err := cmd.Run(); err != nil {
			t.Fatalf("guest CPU decode prefix unavailable; categories=%s", hints.Categories())
		}
		t.Log("guest CPU decoder accepted a bounded audio/video prefix")
	}
}
