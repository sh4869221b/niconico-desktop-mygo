//go:build mygo_experiment_mpv

package main

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// The kit builder pins an independently generated synthetic archive at link time.
// The entry point accepts only an enum. No network upstream or profile is used.
var eosFixtureSHA string

const eosArchiveName = "MyGo-eos-controls.zip"

func eosCase(s string) bool {
	switch s {
	case "control", "rewind", "offset", "declaration":
		return true
	}
	return false
}

func eosAssets(path, want, scenario string) (map[string][]byte, error) {
	if !eosCase(scenario) || len(want) != 64 {
		return nil, errors.New("unrecognized fixture")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("missing fixture archive")
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() > 32<<20 {
		return nil, errors.New("fixture archive size")
	}
	raw, err := io.ReadAll(io.LimitReader(f, st.Size()+1))
	sum := sha256.Sum256(raw)
	if err != nil || int64(len(raw)) != st.Size() || hex.EncodeToString(sum[:]) != want {
		return nil, errors.New("fixture archive digest")
	}
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil || len(z.File) != 4*17 {
		return nil, errors.New("fixture archive layout")
	}
	names := map[string]bool{"master.m3u8": true}
	for _, track := range []string{"audio", "video"} {
		names[track+".m3u8"], names[track+"-init.mp4"] = true, true
		for i := 1; i <= 6; i++ {
			names[fmt.Sprintf("%s-%d.m4s", track, i)] = true
		}
	}
	assets := make(map[string][]byte, len(names))
	seen := make(map[string]bool, len(z.File))
	var total uint64
	for _, item := range z.File {
		arm, name, found := strings.Cut(item.Name, "/")
		if !found || !eosCase(arm) || !names[name] || seen[item.Name] || item.UncompressedSize64 == 0 || item.UncompressedSize64 > 2<<20 {
			return nil, errors.New("unexpected fixture entry")
		}
		seen[item.Name] = true
		if arm != scenario {
			continue
		}
		total += item.UncompressedSize64
		if total > 8<<20 {
			return nil, errors.New("fixture arm size")
		}
		body, err := item.Open()
		if err != nil {
			return nil, errors.New("fixture entry unreadable")
		}
		data, err := io.ReadAll(io.LimitReader(body, int64(item.UncompressedSize64)+1))
		body.Close()
		if err != nil || uint64(len(data)) != item.UncompressedSize64 {
			return nil, errors.New("fixture entry incomplete")
		}
		assets["/"+name] = data
	}
	if len(assets) != len(names) {
		return nil, errors.New("missing fixture entry")
	}
	return assets, nil
}

type eosOrigin map[string][]byte

func (o eosOrigin) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	data, ok := o[r.URL.Path]
	if !ok || r.URL.RawQuery != "" || (r.Method != "GET" && r.Method != "HEAD") {
		http.NotFound(w, r)
		return
	}
	if strings.HasSuffix(r.URL.Path, ".m3u8") {
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	}
	http.ServeContent(w, r, r.URL.Path, time.Time{}, bytes.NewReader(data))
}

func (o eosOrigin) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" || r.URL.Host != deliveryHost || r.URL.User != nil || r.Header.Get("Cookie") != "" {
		return nil, errors.New("unexpected synthetic upstream")
	}
	// This memory-only transport cannot dial any address, including the host
	// used only to satisfy the unchanged production relay URI validator.
	w := httptest.NewRecorder()
	o.ServeHTTP(w, r)
	return w.Result(), nil
}

type eosServer struct {
	port   uint16
	server *http.Server
}

func openEOS(assets eosOrigin, throughRelay bool) (*eosServer, error) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	host := ln.Addr().String()
	var handler http.Handler = assets
	if throughRelay {
		master := &url.URL{Scheme: "https", Host: deliveryHost, Path: "/master.m3u8"}
		relay := &hlsRelay{host: host, playlist: master.String(), client: &http.Client{Transport: assets}}
		if _, err := rand.Read(relay.key[:]); err != nil {
			ln.Close()
			return nil, err
		}
		// The fixture player always opens /master.m3u8. The alias changes
		// only its top-level path. Playlists and fragments use ServeHTTP as-is.
		local, _ := url.Parse(relay.local(master))
		handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/master.m3u8" {
				request := r.Clone(r.Context())
				request.URL.Path = local.Path
				relay.ServeHTTP(w, request)
				return
			}
			relay.ServeHTTP(w, r)
		})
	}
	s := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host {
			http.NotFound(w, r)
			return
		}
		handler.ServeHTTP(w, r)
	}), ReadHeaderTimeout: 3 * time.Second, WriteTimeout: 5 * time.Second}
	go s.Serve(ln)
	return &eosServer{uint16(ln.Addr().(*net.TCPAddr).Port), s}, nil
}

func (s *eosServer) url() string {
	return "http://127.0.0.1:" + strconv.Itoa(int(s.port)) + "/master.m3u8"
}

func openPinnedEOS(scenario string) (*eosServer, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	files, err := eosAssets(filepath.Join(filepath.Dir(exe), eosArchiveName), eosFixtureSHA, scenario)
	if err != nil {
		return nil, err
	}
	return openEOS(files, true)
}
