//go:build mygo_experiment_mpv

// Package mpvfixture serves only locally generated bars and a sine wave.
// The paired manifests have the same declarations and number of fragments.
package mpvfixture

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	Balanced = "balanced"
	Reset    = "timestamp-reset"
)

func ValidCase(s string) bool { return s == Balanced || s == Reset }

type Server struct {
	Port   uint16
	Digest string
	server *http.Server
}

func (s *Server) Close()      { _ = s.server.Close() }
func (s *Server) URL() string { return fmt.Sprintf("http://127.0.0.1:%d/master.m3u8", s.Port) }

// Open builds both elementary streams from fixed lavfi recipes. All URIs in the
// generated playlists are drawn from the in-memory map. Nothing proxies requests.
func Open(ctx context.Context, scenario string) (*Server, error) {
	if !ValidCase(scenario) {
		return nil, errors.New("unknown fixture")
	}
	dir, err := os.MkdirTemp("", "mygo-mpv042-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	assets := map[string][]byte{"/master.m3u8": []byte("#EXTM3U\n#EXT-X-VERSION:7\n" +
		"#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"a\",NAME=\"sine\",DEFAULT=YES,AUTOSELECT=YES,URI=\"audio.m3u8\"\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=160000,CODECS=\"avc1.64000A,mp4a.40.2\",AUDIO=\"a\"\nvideo.m3u8\n")}
	for _, track := range []string{"video", "audio"} {
		folder := filepath.Join(dir, track)
		if err := os.Mkdir(folder, 0700); err != nil {
			return nil, err
		}
		args := []string{"-nostdin", "-loglevel", "error", "-filter_threads", "1", "-f", "lavfi", "-i"}
		if track == "video" {
			args = append(args, "testsrc2=s=160x90:r=15", "-vf",
				"drawbox=x=0:y=0:w=24:h=24:c=red:t=fill:enable='lt(t,2)',drawbox=x=0:y=0:w=24:h=24:c=blue:t=fill:enable='gte(t,2)'", "-c:v", "libx264", "-threads", "1", "-g", "30", "-sc_threshold", "0")
		} else {
			args = append(args, "sine=frequency=440:sample_rate=48000", "-c:a", "aac")
		}
		args = append(args, "-t", "12", "-f", "hls", "-hls_segment_type", "fmp4", "-hls_time", "2",
			"-hls_list_size", "0", "-hls_segment_filename", "part%d.m4s", "local.m3u8")
		cmd := exec.CommandContext(ctx, "ffmpeg", args...)
		cmd.Dir = folder
		if err := cmd.Run(); err != nil {
			return nil, fmt.Errorf("generating %s: %w", track, err)
		}
		init, err := os.ReadFile(filepath.Join(folder, "init.mp4"))
		if err != nil {
			return nil, err
		}
		assets["/"+track+"-init.mp4"] = init
		var list strings.Builder
		fmt.Fprintf(&list, "#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-TARGETDURATION:2\n#EXT-X-MEDIA-SEQUENCE:1\n#EXT-X-MAP:URI=\"%s-init.mp4\"\n", track)
		for ordinal := range 6 {
			source := ordinal
			if scenario == Reset {
				source %= 3
				if ordinal == 3 {
					list.WriteString("#EXT-X-DISCONTINUITY\n")
				}
			}
			data, err := os.ReadFile(filepath.Join(folder, fmt.Sprintf("part%d.m4s", source)))
			if err != nil {
				return nil, err
			}
			name := track + "-" + strconv.Itoa(ordinal+1) + ".m4s"
			assets["/"+name] = data
			fmt.Fprintf(&list, "#EXTINF:2,\n%s\n", name)
		}
		list.WriteString("#EXT-X-ENDLIST\n")
		assets["/"+track+".m3u8"] = []byte(list.String())
	}
	return serveAssets(assets, "")
}

func serveAssets(assets map[string][]byte, digest string) (*Server, error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	server := &http.Server{ReadHeaderTimeout: 3 * time.Second, WriteTimeout: 5 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			value, ok := assets[r.URL.Path]
			if !ok || r.URL.RawQuery != "" || (r.Method != "GET" && r.Method != "HEAD") {
				http.NotFound(w, r)
				return
			}
			if strings.HasSuffix(r.URL.Path, ".m3u8") {
				w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			}
			http.ServeContent(w, r, r.URL.Path, time.Time{}, bytes.NewReader(value))
		})}
	go server.Serve(listener)
	return &Server{Port: uint16(listener.Addr().(*net.TCPAddr).Port), server: server, Digest: digest}, nil
}
