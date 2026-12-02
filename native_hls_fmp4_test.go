package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestHLSFMP4ClockRequiresCompleteDeclaredRangeAndMatchingInit(t *testing.T) {
	init := mp4Box("moov", mp4Box("trak",
		mp4Box("tkhd", mp4U32(0, 0, 0, 1), make([]byte, 68)),
		mp4Box("mdia", mp4Box("mdhd", mp4U32(0, 0, 0, 48000), make([]byte, 8)), mp4Box("hdlr", mp4U32(0, 0), []byte("soun"), make([]byte, 12)))),
		mp4Box("mvex", mp4Box("trex", mp4U32(0, 1, 1, 1024, 0, 0))))
	fragment := append(clockRun(12000, 2), mp4Box("mdat", []byte("fixture-payload-must-not-appear"))...)
	whole := len(init) + len(fragment)
	media, _ := url.Parse("https://" + deliveryHost + "/fixture/audio.m3u8")
	asset, _ := media.Parse("clock.cmfa?fixture=private")
	for _, enabled := range []bool{false, true} {
		for _, protected := range []bool{false, true} {
			t.Run(fmt.Sprintf("enabled=%t/protected=%t", enabled, protected), func(t *testing.T) {
				r := &hlsRelay{host: "127.0.0.1:9999", playlist: media.String(), terminal: &hlsTerminalEvidence{fmp4Enabled: enabled}}
				body := fmt.Sprintf("#EXTM3U\n#EXT-X-MAP:URI=\"clock.cmfa?fixture=private\",BYTERANGE=\"%d@0\"\n"+
					"#EXT-X-MEDIA-SEQUENCE:10\n#EXTINF:2,\n#EXT-X-BYTERANGE:%d@%d\nclock.cmfa?fixture=private\n#EXT-X-ENDLIST\n",
					len(init), len(fragment), len(init))
				if protected {
					body = strings.Replace(body, "#EXT-X-MAP", "#EXT-X-KEY:METHOD=AES-128,URI=\"opaque.key\"\n#EXT-X-MAP", 1)
				}
				mediaCalls := 0
				r.client = &http.Client{Transport: streamTransportFunc(func(req *http.Request) (*http.Response, error) {
					if req.URL.Path == media.Path {
						return &http.Response{StatusCode: 200, ContentLength: int64(len(body)), Header: http.Header{},
							Body: io.NopCloser(strings.NewReader(body))}, nil
					}
					content := init
					first, last := 0, len(init)-1
					if req.Header.Get("Range") == fmt.Sprintf("bytes=%d-%d", len(init), whole-1) {
						mediaCalls++
						content, first, last = fragment, len(init), whole-1
						if mediaCalls == 1 {
							// A clean but shorter HTTP range must not be fed to the clock parser.
							last--
							content = content[:len(content)-1]
						}
					}
					hdr := http.Header{"Content-Range": {fmt.Sprintf("bytes %d-%d/%d", first, last, whole)}}
					size := int64(len(content))
					if mediaCalls == 2 && first != 0 {
						content = content[:len(content)-1] // malformed transfer with full promised range
					}
					return &http.Response{StatusCode: 206, ContentLength: size, Header: hdr, Body: io.NopCloser(bytes.NewReader(content))}, nil
				})}
				r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", r.local(media), nil))
				get := func(first, last int) *httptest.ResponseRecorder {
					req := httptest.NewRequest("GET", r.local(asset), nil)
					req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", first, last))
					w := httptest.NewRecorder()
					r.ServeHTTP(w, req)
					return w
				}

				if w := get(0, len(init)-1); !bytes.Equal(w.Body.Bytes(), init) {
					t.Fatal("initialization bytes were altered")
				}
				for length := range 3 {
					w := get(len(init), whole-1)
					truncated := 0
					if length < 2 {
						truncated = 1
					}
					if !bytes.Equal(w.Body.Bytes(), fragment[:len(fragment)-truncated]) {
						t.Fatal("media bytes were altered")
					}
				}
				s := r.terminal.snapshot()
				if len(s.Coverage) != 1 || s.Coverage[0].CompleteDistinct != 1 || mediaCalls != 3 {
					t.Fatalf("wrong transfer coverage: %+v", s.Coverage)
				}
				clock := s.Coverage[0].Clock
				switch {
				case !enabled:
					if clock != nil {
						t.Fatal("clock was captured without its own opt-in")
					}
				case protected:
					if clock.State != "playlist-protection" || clock.First != nil || clock.ClockOrdinals != 0 {
						t.Fatalf("protected body was inspected: %+v", clock)
					}
				default:
					if clock.State != "scaled" || clock.ClockOrdinals != 1 || clock.TimedOrdinals != 1 ||
						clock.PartialBodies != 2 || clock.First.Ordinal != 10 || clock.Timescale != 48000 ||
						*clock.MaxDTSEndTicks != 14048 || clock.Track != "audio" {
						t.Fatalf("wrong range clock evidence: %+v", clock)
					}
				}
				serialized, err := json.Marshal(s)
				if err != nil || bytes.Contains(serialized, []byte("private")) ||
					bytes.Contains(serialized, []byte("fixture-payload")) || bytes.Contains(serialized, []byte("opaque.key")) ||
					bytes.Contains(serialized, []byte(r.token(asset.String()))) {
					t.Fatal("receipt exposed fixture data or a resource identity")
				}
			})
		}
	}
}

func TestHLSFMP4MappingRequiresExplicitStableInitRange(t *testing.T) {
	for _, input := range []string{
		"#EXT-X-MAP:URI=\"init.mp4\",BYTERANGE=\"10\"",
		"#EXT-X-MAP:URI=\"init.mp4\"\na.cmfa\n#EXT-X-MAP:URI=\"new.mp4\"",
		"#EXT-X-MAP:X-URI=\"init.mp4\"",
		"#EXT-X-MAP:URI=\"init.mp4\",URI=\"new.mp4\"",
		"#EXT-X-MAP:URI=\"init.mp4\",BYTERANGE=\"10@0\",BYTERANGE=\"10@0\"",
	} {
		if got := hlsFMP4Plan(input, func(s string) string { return s }); got.state != "unsupported-init-mapping" {
			t.Fatalf("ambiguous mapping was retained: %+v", got)
		}
	}
	if got := hlsFMP4Plan("#EXT-X-KEY:METHOD=NONE,METHOD=AES-128,URI=\"opaque.key\"", func(s string) string { return s }); got.state != "playlist-protection" {
		t.Fatalf("invalid protection declaration allowed observation: %+v", got)
	}
	ref, ok := fmp4MapRef("BYTERANGE=\"10@0\",URI=\"init,fragment.mp4\"", func(s string) string { return s })
	if !ok || ref.token != "init,fragment.mp4" || ref.first != 0 || ref.last != 9 {
		t.Fatalf("valid quoted MAP attribute misclassified: %+v", ref)
	}
}
