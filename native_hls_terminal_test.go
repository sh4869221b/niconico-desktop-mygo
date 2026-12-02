package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestHLSTerminalSanitizedFixtureDistinguishesExtentAndRelayFailures(t *testing.T) {
	target, _ := url.Parse("https://" + deliveryHost + "/synthetic/index.m3u8")
	r := &hlsRelay{host: "127.0.0.1:9999", playlist: target.String(), terminal: &hlsTerminalEvidence{}}
	code := http.StatusOK
	body := "#EXTM3U\n#EXTINF:2.125,private-text\nfragment.cmfv?signed=opaque\n#EXTINF:3.5,\nfinal.cmfv\n#EXT-X-ENDLIST\n"
	r.client = &http.Client{Transport: streamTransportFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	for range 2 {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", r.local(target), nil))
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "#EXT-X-ENDLIST") {
			t.Fatal("relay did not deliver the sanitized fixture")
		}
	}
	code = http.StatusForbidden
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", r.local(target), nil))
	s := r.terminal.snapshot()
	if len(s.Playlists) != 1 || s.Playlists[0] != (hlsPlaylistExtent{Track: "video", Segments: 2, EndList: true, DurationOK: true, DurationMS: 5625}) ||
		s.LastRejectedStatus != 403 || s.RejectedResponses != 1 || s.InFlight != 0 {
		t.Fatalf("wrong sanitized relay evidence: %+v", s)
	}
	got, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{"private-text", "fragment", "signed", "opaque", "http:", "https:", deliveryHost} {
		if strings.Contains(string(got), token) {
			t.Fatalf("retained private payload field %q", token)
		}
	}
}

func TestHLSTerminalDoesNotClaimOpenOrMalformedPlaylistIsComplete(t *testing.T) {
	open := summarizeHLSMedia("#EXTM3U\n#EXT-X-MEDIA-SEQUENCE:7\n#EXTINF:10,\na.cmfa\n")
	if open.EndList || !open.DurationOK || open.Sequence != 7 || open.Track != "audio" {
		t.Fatalf("open extent: %+v", open)
	}
	bad := summarizeHLSMedia("#EXTM3U\n#EXTINF:NaN,\na.cmfa\n#EXT-X-ENDLIST\n")
	if bad.DurationOK {
		t.Fatal("invalid duration was admitted")
	}
	if got := summarizeHLSMedia("#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1000\nvariant.m3u8\n"); got.Segments != 0 {
		t.Fatal("variant list was counted as media")
	}
}

func TestHLSTerminalRecordsShortMediaCopyWithoutCallingItAPlaylist(t *testing.T) {
	target, _ := url.Parse("https://" + deliveryHost + "/synthetic/fragment.cmfv")
	r := &hlsRelay{host: "127.0.0.1:9999", terminal: &hlsTerminalEvidence{}}
	r.client = &http.Client{Transport: streamTransportFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusPartialContent, Header: http.Header{}, ContentLength: 10,
			Body: io.NopCloser(strings.NewReader("abc"))}, nil
	})}
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", r.local(target), nil))
	if s := r.terminal.snapshot(); s.MediaCopyFailures != 1 || s.PlaylistFailures != 0 ||
		s.RejectedResponses != 0 || len(s.Playlists) != 0 {
		t.Fatalf("short copy was interpreted as declared extent or an HTTP rejection: %+v", s)
	}
}
