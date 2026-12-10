package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/video"
)

var (
	seekSegmentName = regexp.MustCompile(`^[A-Za-z0-9_-]+\.m4s$`)
	seekMapLine     = regexp.MustCompile(`^#EXT-X-MAP:URI="([A-Za-z0-9_-]+\.mp4)"$`)
	seekNumberLine  = regexp.MustCompile(`^#EXT-X-(?:VERSION|TARGETDURATION):[0-9]+$`)
	seekDuration    = regexp.MustCompile(`^#EXTINF:[0-9]+(?:\.[0-9]+)?,$`)
	seekDigest      = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

type seekProof struct {
	AtMS     int64  `json:"at_ms"`
	Skipped  int    `json:"skipped"`
	FirstPTS int64  `json:"first_pts"`
	TimeBase string `json:"time_base"`
	Frames   string `json:"frames_sha256"`
}

func (p seekProof) timestamp() time.Duration {
	numerator, denominator, ok := strings.Cut(p.TimeBase, "/")
	n, nErr := strconv.Atoi(numerator)
	d, dErr := strconv.Atoi(denominator)
	if !ok || nErr != nil || dErr != nil || n <= 0 || d <= 0 {
		return 0
	}
	return time.Duration(float64(p.FirstPTS) * float64(n) / float64(d) * float64(time.Second))
}

type seekCertificate struct {
	Version  int               `json:"version"`
	Origin   string            `json:"origin"`
	Manifest string            `json:"manifest_sha256"`
	Files    map[string]string `json:"files"`
	Points   []seekProof       `json:"points"`
}

type seekManifest struct {
	headers  []string
	segments [][2]string
	init     string
	sequence int
}

func parseSeekManifest(data []byte) (seekManifest, error) {
	var p seekManifest
	var declaredIndependent, vod, hasSequence bool
	var pending string
	errSyntax := errors.New("unsupported certified playlist syntax")
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) < 3 || strings.TrimSpace(lines[0]) != "#EXTM3U" ||
		strings.TrimSpace(lines[len(lines)-1]) != "#EXT-X-ENDLIST" {
		return p, errSyntax
	}
	p.headers = append(p.headers, "#EXTM3U")
	for _, raw := range lines[1 : len(lines)-1] {
		line := strings.TrimSpace(raw)
		switch {
		case pending != "":
			if !seekSegmentName.MatchString(line) {
				return p, errSyntax
			}
			p.segments = append(p.segments, [2]string{pending, line})
			pending = ""
		case seekDuration.MatchString(line):
			pending = line
		case line == "#EXT-X-INDEPENDENT-SEGMENTS" && !declaredIndependent:
			declaredIndependent = true
			p.headers = append(p.headers, line)
		case line == "#EXT-X-PLAYLIST-TYPE:VOD" && !vod:
			vod = true
			p.headers = append(p.headers, line)
		case strings.HasPrefix(line, "#EXT-X-MEDIA-SEQUENCE:") && !hasSequence:
			sequence, err := strconv.Atoi(strings.TrimPrefix(line, "#EXT-X-MEDIA-SEQUENCE:"))
			if err != nil || sequence < 0 || sequence > 1<<30 {
				return p, errSyntax
			}
			hasSequence, p.sequence = true, sequence
		case seekNumberLine.MatchString(line):
			p.headers = append(p.headers, line)
		default:
			match := seekMapLine.FindStringSubmatch(line)
			if match == nil || p.init != "" || len(p.segments) != 0 {
				return p, errSyntax
			}
			p.init = match[1]
			p.headers = append(p.headers, line)
		}
	}
	if pending != "" || !declaredIndependent || !vod || !hasSequence || p.init == "" || len(p.segments) < 2 {
		return p, errSyntax
	}
	return p, nil
}

type certifiedVideoSeek struct {
	certificate seekCertificate
	manifest    seekManifest
	content     map[string][]byte
	failRange   bool
}

func readSeekFile(dir, name string, limit int64) ([]byte, error) {
	path := filepath.Join(dir, name)
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > limit || limit < 0 {
		return nil, errors.New("seek fixture file unavailable or outside snapshot limit")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, errors.New("seek fixture resource could not be snapshotted")
	}
	return data, nil
}

func seekSHA(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func loadCertifiedVideoSeek(dir string, failRange bool) (*certifiedVideoSeek, error) {
	record, err := readSeekFile(dir, "video-seek-plan.json", 64<<10)
	if err != nil {
		return nil, err
	}
	p := &certifiedVideoSeek{failRange: failRange}
	c := &p.certificate
	if json.Unmarshal(record, c) != nil || c.Version != 1 || len(c.Points) != 3 {
		return nil, errors.New("invalid seek fixture certificate")
	}
	data, err := readSeekFile(dir, "index.m3u8", 64<<10)
	if err != nil || seekSHA(data) != c.Manifest {
		return nil, errors.New("seek fixture manifest changed since certification")
	}
	p.manifest, err = parseSeekManifest(data)
	if err != nil {
		return nil, err
	}
	var names = []string{p.manifest.init}
	for _, segment := range p.manifest.segments {
		names = append(names, segment[1])
	}
	remaining := int64(16 << 20)
	p.content = make(map[string][]byte, len(names))
	for _, name := range names {
		if _, duplicate := p.content[name]; duplicate {
			return nil, errors.New("seek fixture reuses a segment")
		}
		body, err := readSeekFile(dir, name, remaining)
		if err != nil || seekSHA(body) != c.Files[name] {
			return nil, errors.New("seek fixture segment changed since certification")
		}
		remaining -= int64(len(body))
		p.content[name] = body
	}
	for i, milliseconds := range []int64{0, 11250, 176750} {
		point := c.Points[i]
		wantSkip := i != 0
		if point.AtMS != milliseconds || point.Skipped < 0 || point.Skipped >= len(p.manifest.segments) ||
			(point.Skipped > 0) != wantSkip || !seekDigest.MatchString(point.Frames) ||
			!seekTimeBase.MatchString(point.TimeBase) || (i != 0 &&
			(point.timestamp() < time.Duration(milliseconds)*time.Millisecond ||
				point.timestamp() > time.Duration(milliseconds+40)*time.Millisecond)) {
			return nil, errors.New("unrecognized seek fixture proof")
		}
	}
	return p, nil
}

var seekTimeBase = regexp.MustCompile(`^[0-9]+/[1-9][0-9]*$`)

func (p *certifiedVideoSeek) open(ctx context.Context, at time.Duration, origin string) (video.FFmpegVideoSeekWindow, seekProof) {
	var proof seekProof
	for _, point := range p.certificate.Points {
		if at == time.Duration(point.AtMS)*time.Millisecond {
			proof = point
		}
	}
	if proof.Skipped == 0 || origin != p.certificate.Origin || ctx.Err() != nil {
		return video.FFmpegVideoSeekWindow{}, proof
	}
	var manifest strings.Builder
	for _, line := range p.manifest.headers {
		manifest.WriteString(line + "\n")
	}
	fmt.Fprintf(&manifest, "#EXT-X-MEDIA-SEQUENCE:%d\n", p.manifest.sequence+proof.Skipped)
	for _, segment := range p.manifest.segments[proof.Skipped:] {
		manifest.WriteString(segment[0] + "\n" + segment[1] + "\n")
	}
	manifest.WriteString("#EXT-X-ENDLIST\n")

	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return video.FFmpegVideoSeekWindow{}, proof
	}
	host := listener.Addr().String()
	firstName := p.manifest.segments[proof.Skipped][1]
	windowCtx, fail := context.WithCancel(ctx)
	mux := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host || r.URL.RawQuery != "" || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
			http.NotFound(w, r)
			return
		}
		w = seekWindowResponse{ResponseWriter: w, fail: fail}
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == "window.m3u8" {
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			http.ServeContent(w, r, name, time.Time{}, strings.NewReader(manifest.String()))
			return
		}
		body, exists := p.content[name]
		if !exists {
			http.NotFound(w, r)
			return
		}
		if p.failRange && name == firstName {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(body))
	})
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 2 * time.Second, WriteTimeout: 5 * time.Second}
	go func() { _ = server.Serve(listener) }()
	stop := context.AfterFunc(ctx, func() { _ = server.Close() })
	return video.FFmpegVideoSeekWindow{
		Context: windowCtx, Input: "http://" + host + "/window.m3u8", FirstPTS: proof.timestamp(),
		Close: func() { fail(); stop(); _ = server.Close() },
	}, proof
}

type seekWindowResponse struct {
	http.ResponseWriter
	fail func()
}

func (w seekWindowResponse) WriteHeader(status int) {
	w.ResponseWriter.WriteHeader(status)
	if status >= http.StatusBadRequest {
		w.fail()
	}
}

const seekTestManifest = "#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-TARGETDURATION:3\n#EXT-X-MEDIA-SEQUENCE:0\n" +
	"#EXT-X-PLAYLIST-TYPE:VOD\n#EXT-X-INDEPENDENT-SEGMENTS\n#EXT-X-MAP:URI=\"init.mp4\"\n" +
	"#EXTINF:3.000000,\none.m4s\n#EXTINF:3.000000,\ntwo.m4s\n#EXT-X-ENDLIST\n"

func TestSeekManifestRejectsUnprovenHLS(t *testing.T) {
	for name, data := range map[string]string{
		"non-independent": strings.Replace(seekTestManifest, "#EXT-X-INDEPENDENT-SEGMENTS\n", "", 1),
		"discontinuity":   strings.Replace(seekTestManifest, "one.m4s\n", "one.m4s\n#EXT-X-DISCONTINUITY\n", 1),
		"byte-range":      strings.Replace(seekTestManifest, "one.m4s\n", "#EXT-X-BYTERANGE:16@0\none.m4s\n", 1),
		"remote":          strings.Replace(seekTestManifest, "one.m4s\n", "https://example.invalid/one.m4s\n", 1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := parseSeekManifest([]byte(data)); err == nil {
				t.Fatal("unsupported HLS qualified for a video window")
			}
		})
	}
}

func TestCertifiedSeekRequiresUnchangedBytesAndFallsBackOnRangeFailure(t *testing.T) {
	dir := t.TempDir()
	c := seekCertificate{Version: 1, Origin: "-0.033008",
		Manifest: seekSHA([]byte(seekTestManifest)), Files: make(map[string]string)}
	for _, name := range []string{"init.mp4", "one.m4s", "two.m4s"} {
		data := []byte(name)
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
		c.Files[name] = seekSHA(data)
	}
	for _, ms := range []int64{0, 11250, 176750} {
		point := seekProof{AtMS: ms, FirstPTS: ms * 15360 / 1000, TimeBase: "1/15360", Frames: seekSHA(nil)}
		if ms != 0 {
			point.Skipped = 1
		}
		c.Points = append(c.Points, point)
	}
	record, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"index.m3u8": []byte(seekTestManifest), "video-seek-plan.json": record} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	p, err := loadCertifiedVideoSeek(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []struct {
		at     time.Duration
		origin string
	}{{0, c.Origin}, {11251 * time.Millisecond, c.Origin}, {11250 * time.Millisecond, "0"}} {
		if window, _ := p.open(t.Context(), query.at, query.origin); window.Input != "" {
			t.Fatal("an uncertified time or origin produced a shortened playlist")
		}
	}
	window, _ := p.open(t.Context(), 11250*time.Millisecond, c.Origin)
	defer window.Close()
	resp, err := http.Get(window.Input)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusOK || strings.Contains(string(body), "one.m4s") ||
		!strings.Contains(string(body), "#EXT-X-MEDIA-SEQUENCE:1") {
		t.Fatalf("unexpected tail playlist: status=%d", resp.StatusCode)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, strings.TrimSuffix(window.Input, "window.m3u8")+"two.m4s", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Range", "bytes=0-3")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("expected range rejection, got %d", resp.StatusCode)
	}
	select {
	case <-window.Context.Done():
	case <-time.After(time.Second):
		t.Fatal("failed range did not cancel the candidate")
	}
	if err := os.WriteFile(filepath.Join(dir, "two.m4s"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadCertifiedVideoSeek(dir, false); err == nil {
		t.Fatal("changed fragment passed certification")
	}
}
