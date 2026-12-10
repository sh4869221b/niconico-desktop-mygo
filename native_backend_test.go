package main

import (
	"encoding/base64"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestFFmpegBackendSettingsPersistWithExistingPreferences(t *testing.T) {
	path := filepath.Join(t.TempDir(), "playback.json")
	if err := os.WriteFile(path, []byte(`{"player":"native","nativeQuality":"high"}`), 0600); err != nil {
		t.Fatal(err)
	}
	b := &browser{playbackPath: path}
	old, err := loadPlayback(path)
	if err != nil || old.Backend != nativeBackendSystem {
		t.Fatalf("existing preference should select the system engine: %v, %v", old.Backend, err)
	}
	if nativeFFmpegSupported {
		view := ui.NewTester(b.drawPlaybackSettings, 900, 760)
		chooseSearchOption(t, view, "独自プレーヤーの再生方式", 1)
		if b.nativeBackend.kind != nativeBackendFFmpeg || !view.HasText("FFmpeg が未指定です") {
			t.Fatalf("settings did not expose the FFmpeg selection and missing binary")
		}
	}
	choice := nativeBackendSettings{kind: nativeBackendFFmpeg, executable: `C:\Test Programs\ffmpeg.exe`}
	b.saveNativeBackend(choice)
	prefs, err := loadPlayback(path)
	if err != nil || prefs.Player != nativePlayback || prefs.streamQuality() != qualityHigh ||
		prefs.Backend != choice.kind || prefs.FFmpegExecutable != choice.executable {
		t.Fatalf("settings after reload: %+v, %v", prefs, err)
	}
	if choice.quality(qualityAuto) != qualityEconomy || choice.quality(qualityHigh) != qualityHigh ||
		(nativeBackendSettings{}).quality(qualityAuto) != qualityAuto {
		t.Fatal("FFmpeg must use a single rendition; system quality selection must remain automatic")
	}
}

func TestFFmpegHLSRelayOnlyExposesOpaqueURLs(t *testing.T) {
	const manifest = "https://" + deliveryHost + "/vod/master.m3u8?ticket=synthetic-signed-value"
	const segment = "https://" + deliveryHost + "/vod/video.m4s?segment=synthetic-segment-value"
	local, relay, err := startHLSRelay(t.Context(), nativeSource{playlist: manifest, delivery: []*http.Cookie{
		{Name: "domand_bid", Value: "synthetic-delivery-cookie"}, {Name: "user_session", Value: "must-not-send"},
	}}, true)
	if err != nil {
		t.Fatal(err)
	}
	assertOpaque := func(local, source string) {
		t.Helper()
		u, _ := url.Parse(local)
		if u == nil || u.Scheme != "http" || u.Host != relay.host || u.RawQuery != "" ||
			strings.Count(u.Path, "/") != 1 || strings.Contains(local, base64.RawURLEncoding.EncodeToString([]byte(source))) {
			t.Fatalf("unexpected relay address: %v", u)
		}
	}
	assertOpaque(local, manifest)
	requests := make(chan string, 3)
	relay.client.Transport = streamTransportFunc(func(r *http.Request) (*http.Response, error) {
		requests <- r.URL.String()
		if r.Header.Get("Cookie") != "domand_bid=synthetic-delivery-cookie" {
			t.Error("incorrect upstream relay credentials")
		}
		body := "synthetic-segment"
		if r.URL.String() == manifest {
			body = "#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-TARGETDURATION:1\n#EXTINF:1,\n" + segment + "\n#EXT-X-ENDLIST\n"
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	fetch := func(address string, want int) string {
		t.Helper()
		res, err := http.Get(address)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != want {
			t.Fatalf("response: %d, %v", res.StatusCode, err)
		}
		return string(body)
	}
	body := fetch(local, 200)
	if strings.Contains(body, "synthetic-") || strings.Contains(body, deliveryHost) {
		t.Fatal("upstream address or credential was forwarded")
	}
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "http://") {
			assertOpaque(line, segment)
			if out := fetch(line, 200); out != "synthetic-segment" {
				t.Fatalf("wrong relayed segment: %q", out)
			}
		}
	}
	fetch(local+"?other=1", 404)
	if len(requests) != 2 || <-requests != manifest || <-requests != segment {
		t.Fatal("wrong upstream requests")
	}
}

func TestFFmpegRelayRewritesKnownHLSURIAttributes(t *testing.T) {
	base, _ := url.Parse("https://" + deliveryHost + "/vod/master.m3u8")
	route := func(u *url.URL) string { return "http://127.0.0.1:20" + u.Path }
	body := "#EXTM3U\r\n#EXT-X-MEDIA:TYPE=AUDIO,NAME=\"test, audio\",URI=\"audio.m3u8?secret=synthetic\"\r\n#EXT-X-STREAM-INF:BANDWIDTH=200000,AUDIO=\"a\"\nvideo.m3u8\n"
	result, err := rewriteFFmpegHLS(body, base, route)
	if err != nil || !strings.Contains(result, `URI="http://127.0.0.1:20/vod/audio.m3u8"`) ||
		!strings.Contains(result, "http://127.0.0.1:20/vod/video.m3u8") || strings.Contains(result, "secret") {
		t.Fatalf("invalid rewrite: %v %q", err, result)
	}
	for _, line := range []string{`#EXT-X-CONTENT-STEERING:SERVER-URI="https://example.invalid/data"`,
		`#EXT-X-KEY:METHOD=AES-128,URI="https://example.invalid/key"`, `#EXT-X-MAP:URI=init.mp4`,
		`#EXT-X-MAP:URI="init.mp4",URI="again.mp4"`, "https://example.invalid/media.m4s"} {
		if _, err := rewriteFFmpegHLS("#EXTM3U\n"+line+"\n#EXT-X-ENDLIST\n", base, route); err == nil {
			t.Errorf("accepted unsupported playlist line %q", line)
		}
	}
}
